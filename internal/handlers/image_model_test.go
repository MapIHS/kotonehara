package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MapIHS/kotonehara/internal/commands"
	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/message"
	"github.com/MapIHS/kotonehara/internal/service/comfyui"
	"github.com/MapIHS/kotonehara/internal/service/openai"
)

func noModelList(context.Context) ([]comfyui.Model, error) { return nil, errors.New("modal mati") }

func savedModel(name string) func(context.Context, *message.Message) (string, error) {
	return func(context.Context, *message.Message) (string, error) { return name, nil }
}

func TestImageUsesTheRightModel(t *testing.T) {
	for name, tc := range map[string]struct{ saved, query, model string }{
		"default":            {"", "kucing", "realistis"},
		"saved":              {"anime", "kucing", "anime"},
		"option":             {"", "kucing --anime", "anime"},
		"option beats saved": {"anime", "kucing --realistis", "realistis"},
	} {
		r := newImageRun()
		r.service.chosen = savedModel(tc.saved)
		r.service.run(t.Context(), r.message("111", tc.query))
		if r.request.Model != tc.model || !strings.HasPrefix(r.caption, "Model: "+tc.model) {
			t.Errorf("%s: request = %+v, caption = %q", name, r.request, r.caption)
		}
	}
}

// The checker must judge exactly what the GPU receives.
func TestTagsAreCheckedWithThePrompt(t *testing.T) {
	r := newImageRun()
	r.service.run(t.Context(), r.message("111", "kucing --anime --tinggi"))
	if got := strings.Join(r.steps, ","); got != "jatah,tag,periksa,generate,kirim png,hitung" {
		t.Fatalf("steps = %s", got)
	}
	if r.checked != [2]string{"kucing", "1cat, kucing"} || r.request != (comfyui.Request{Model: "anime", Prompt: r.checked[1], Width: 832, Height: 1216}) {
		t.Fatalf("checked %q, generated %+v", r.checked, r.request)
	}

	r = newImageRun()
	r.service.tags = func(context.Context, string) (string, error) { return "", errors.New("AI mati") }
	r.service.run(t.Context(), r.message("111", "kucing --anime"))
	if got := strings.Join(r.steps, ","); got != "jatah" || !strings.Contains(r.lastReply(), "anime") {
		t.Fatalf("failed tags: steps = %s, reply = %q", got, r.lastReply())
	}
}

func TestImageWorksWithoutModelList(t *testing.T) {
	r := newImageRun()
	r.service.models = noModelList
	r.service.run(t.Context(), r.message("111", "kucing"))
	if r.request != (comfyui.Request{Prompt: "kucing", Width: 1024, Height: 1024}) || strings.Contains(r.caption, "Model") {
		t.Fatalf("request = %+v, caption = %q", r.request, r.caption)
	}
	// A different model must never be swapped in silently.
	for saved, query := range map[string]string{"anime": "kucing", "": "kucing --anime"} {
		r := newImageRun()
		r.service.models, r.service.chosen = noModelList, savedModel(saved)
		r.service.run(t.Context(), r.message("111", query))
		if len(r.steps) != 0 || !strings.Contains(r.lastReply(), "Daftar model") {
			t.Fatalf("saved %q, %q: steps = %v, reply = %q", saved, query, r.steps, r.lastReply())
		}
	}
}

func TestSavedModelThatDisappeared(t *testing.T) {
	r := newImageRun()
	r.service.chosen = savedModel("dihapus")
	r.service.run(t.Context(), r.message("111", "kucing"))
	if r.request.Model != "realistis" || !strings.HasPrefix(r.caption, "Model: realistis") {
		t.Fatalf("request = %+v, caption = %q", r.request, r.caption)
	}
}

func TestUnknownModelOption(t *testing.T) {
	r := newImageRun()
	r.service.run(t.Context(), r.message("111", "kucing --hd"))
	reply := r.lastReply()
	if len(r.steps) != 0 || !strings.Contains(reply, "--hd") || !strings.Contains(reply, "--anime") || !strings.Contains(reply, "--tinggi") {
		t.Fatalf("steps = %v, reply = %q", r.steps, reply)
	}
}

func TestImageTags(t *testing.T) {
	const prompt = "gadis berambut biru di pantai"
	ask := func(answer string, err error) func(context.Context, []openai.Message) (string, error) {
		return func(_ context.Context, messages []openai.Message) (string, error) {
			var data map[string]string
			if len(messages) != 2 || json.Unmarshal([]byte(messages[1].Content), &data) != nil || data["prompt"] != prompt {
				t.Fatalf("unexpected messages: %+v", messages)
			}
			return answer, err
		}
	}
	for answer, want := range map[string]string{
		"1girl, blue hair, beach":                       "1girl, blue hair, beach",
		" `1girl, blue hair,\n beach,` \n":              "1girl, blue hair, beach",
		`1girl, firefly \(honkai\), smile.`:             `1girl, firefly \(honkai\), smile`,
		"<think>a girl, so 1girl</think>\n1girl, beach": "1girl, beach",
	} {
		if got, err := imageTags(t.Context(), ask(answer, nil), prompt); err != nil || got != want {
			t.Errorf("%q = %q, %v", answer, got, err)
		}
	}
	for _, answer := range []string{
		"", " , ", "1girl, 青い髪", strings.Repeat("a, ", 400),
		"<think>We need one line, lowercase, max 40", // cut off before the answer
		"Here are the tags for the image that the user asked me to describe for them: 1girl",
	} {
		if got, err := imageTags(t.Context(), ask(answer, nil), prompt); err == nil {
			t.Errorf("accepted %.30q as %q", answer, got)
		}
	}
	if _, err := imageTags(t.Context(), ask("1girl", errors.New("AI mati")), prompt); err == nil {
		t.Error("AI error was hidden")
	}
}

func TestCheckSeesTags(t *testing.T) {
	err := checkImagePrompt(t.Context(), func(_ context.Context, messages []openai.Message) (string, error) {
		var data map[string]string
		if err := json.Unmarshal([]byte(messages[1].Content), &data); err != nil || data["prompt"] != "kucing" || data["tag"] != "1cat" {
			t.Fatalf("data = %v, %v", data, err)
		}
		return "AMAN", nil
	}, "kucing", "1cat")
	if err != nil {
		t.Fatal(err)
	}
}

func TestImageCatalogCaching(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		var fail error
		catalog := &imageCatalog{load: func(context.Context) ([]comfyui.Model, error) {
			calls++
			if fail != nil {
				return nil, fail
			}
			return testModels, nil
		}}
		expect := func(step string, wantCalls int, wantErr error) {
			t.Helper()
			got, err := catalog.list(t.Context())
			if calls != wantCalls || !errors.Is(err, wantErr) || (err == nil) != slices.Equal(got, testModels) {
				t.Fatalf("%s: %d calls, %d models, %v", step, calls, len(got), err)
			}
		}
		fail = errors.New("modal mati")
		expect("first load fails", 1, fail)
		expect("failure is remembered briefly", 1, fail)
		time.Sleep(time.Minute + time.Second)
		fail = nil
		expect("retried after a minute", 2, nil)
		expect("fresh list", 2, nil)
		time.Sleep(10*time.Minute + time.Second)
		fail = errors.New("modal mati")
		expect("stale list survives a failure", 3, nil)
		expect("no retry storm", 3, nil)
	})
}

type modelRun struct {
	*imageRun
	service *imageModelService
	saved   string
}

func newModelRun(saved string) *modelRun {
	r := &modelRun{imageRun: newImageRun(), saved: saved}
	r.service = &imageModelService{
		prefix: ".",
		models: func(context.Context) ([]comfyui.Model, error) { return testModels, nil },
		chosen: func(context.Context, *message.Message) (string, error) { return r.saved, nil },
		choose: func(_ context.Context, _ *message.Message, model string) error { r.saved = model; return nil },
	}
	return r
}

func TestModelList(t *testing.T) {
	for saved, want := range map[string]string{
		"":        "1. *realistis* (dipakai) – foto dan gambar umum\n2. *anime* – ilustrasi anime",
		"anime":   "1. *realistis* – foto dan gambar umum\n2. *anime* (dipakai) – ilustrasi anime",
		"dihapus": "1. *realistis* (dipakai) – foto dan gambar umum\n2. *anime* – ilustrasi anime",
	} {
		r := newModelRun(saved)
		r.service.run(t.Context(), r.message("111", ""))
		if !strings.Contains(r.lastReply(), want) || !strings.Contains(r.lastReply(), ".model anime") {
			t.Errorf("saved %q: %q", saved, r.lastReply())
		}
	}
}

func TestModelChoice(t *testing.T) {
	for _, query := range []string{"anime", " ANIME ", "2", "--anime", "—anime"} {
		r := newModelRun("")
		r.service.run(t.Context(), r.message("111", query))
		if r.saved != "anime" || !strings.Contains(r.lastReply(), "sekarang *anime*") {
			t.Errorf("%q: saved %q, reply %q", query, r.saved, r.lastReply())
		}
	}
	for _, query := range []string{"0", "3", "-1", "pony", "anime realistis"} {
		r := newModelRun("realistis")
		r.service.run(t.Context(), r.message("111", query))
		if r.saved != "realistis" || !strings.Contains(r.lastReply(), "tidak ada") || !strings.Contains(r.lastReply(), "2. *anime*") {
			t.Errorf("%q: saved %q, reply %q", query, r.saved, r.lastReply())
		}
	}
}

func TestModelFailures(t *testing.T) {
	r := newModelRun("realistis")
	r.service.models = noModelList
	r.service.run(t.Context(), r.message("111", "anime"))
	if r.saved != "realistis" || !strings.Contains(r.lastReply(), "Daftar model") {
		t.Fatalf("saved %q, reply %q", r.saved, r.lastReply())
	}
	r = newModelRun("")
	r.service.choose = func(context.Context, *message.Message, string) error { return errors.New("db mati") }
	r.service.run(t.Context(), r.message("111", "anime"))
	if !strings.Contains(r.lastReply(), "gagal disimpan") {
		t.Fatalf("reply = %q", r.lastReply())
	}
}

func TestModelCommandNeedsConfiguration(t *testing.T) {
	r := newImageRun()
	imageModelCmd(t.Context(), nil, r.message("111", ""), config.Config{ComfyUIURL: "https://a.example.com", ComfyUITokenID: "wk", ComfyUITokenSecret: "ws"})
	if !strings.Contains(r.lastReply(), "belum dikonfigurasi") {
		t.Fatalf("reply = %q", r.lastReply())
	}
}

func TestModelCommandIsFree(t *testing.T) {
	for _, command := range commands.Commands() {
		if command.Name == "model" {
			if !command.IsPrefix || !command.SkipQuota || command.IsQuery || command.IsOwner || command.IsPrivate {
				t.Fatalf("unexpected settings: %+v", command)
			}
			return
		}
	}
	t.Fatal(".model is not registered")
}
