package commands

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/MapIHS/kotonehara/internal/clients"
	"github.com/MapIHS/kotonehara/internal/identity"
	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/message"
	"go.mau.fi/whatsmeow/types"
)

func TestQuotaComesBackWhenAServerFails(t *testing.T) {
	jid := types.NewJID("628123", types.DefaultUserServer)
	fail := func(cause error) func(context.Context, *message.Message) {
		return func(ctx context.Context, m *message.Message) { m.Fail(ctx, "Gagal mengunduh.", cause) }
	}
	broken := fail(context.DeadlineExceeded)
	stop := func() {}
	for name, tc := range map[string]struct {
		run     func(context.Context, *message.Message)
		command Command
		message func(*message.Message)
		refused bool // By the quota.
		want    int
	}{
		"success":           {run: func(ctx context.Context, m *message.Message) { _, _ = m.Reply(ctx, "beres") }},
		"wrong link":        {run: fail(nil)},
		"private post":      {run: fail(errors.New("404"))},
		"server failure":    {run: broken, want: 1},
		"panic":             {run: func(context.Context, *message.Message) { panic("rusak") }, want: 1},
		"bot stops":         {run: func(context.Context, *message.Message) { stop() }, want: 1},
		"a page of theirs":  {run: broken, command: Command{NoRefund: true}},
		"panic on a page":   {run: func(context.Context, *message.Message) { panic("rusak") }, command: Command{NoRefund: true}, want: 1},
		"free command":      {run: broken, command: Command{SkipQuota: true}},
		"free query":        {run: broken, command: Command{FreeQuery: func(string) bool { return true }}},
		"owner":             {run: broken, message: func(m *message.Message) { m.IsOwner = true }},
		"quota is used up":  {run: broken, refused: true},
		"missing the query": {run: broken, command: Command{IsQuery: true}},
	} {
		t.Run(name, func(t *testing.T) {
			isolateCommands(t)
			var output bytes.Buffer
			log.SetOutput(&output)
			defer log.SetOutput(os.Stderr)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			stop = cancel
			SetQuotaCheck(func(context.Context, string, []string) (bool, string, error) { return !tc.refused, "habis", nil })
			refunds := 0
			SetQuotaRefund(func(ctx context.Context, user string) (bool, error) {
				refunds++
				if _, limited := ctx.Deadline(); user != jid.String() || ctx.Err() != nil || !limited {
					t.Errorf("refund for %q, %v", user, ctx.Err())
				}
				return true, nil
			})
			command := tc.command
			command.Name, command.IsPrefix = "unduh", true
			command.Exec = func(ctx context.Context, _ *clients.Client, m *message.Message, _ config.Config) { tc.run(ctx, m) }
			Register(&command)
			m := outcomeMessage(".unduh")
			m.Identity = identity.New(jid, types.EmptyJID)
			if tc.message != nil {
				tc.message(m)
			}
			func() {
				defer func() { _ = recover() }()
				CommandExec(ctx, nil, m, config.Config{Prefix: "."})
			}()
			if refunds != tc.want {
				t.Errorf("%d refunds, want %d", refunds, tc.want)
			}
			if got := output.String(); strings.Contains(got, "quota: one use of unduh given back") != (tc.want == 1) || strings.Contains(got, "628123") {
				t.Errorf("logged %q", got)
			}
		})
	}
}

func TestRefundThatDoesNotHappenIsNotClaimed(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want string
	}{"nothing to give back": {nil, ""}, "no database": {errors.New("database gone"), "quota refund: database gone\n"}} {
		t.Run(name, func(t *testing.T) {
			isolateCommands(t)
			var output bytes.Buffer
			log.SetOutput(&output)
			log.SetFlags(0)
			defer func() { log.SetOutput(os.Stderr); log.SetFlags(log.LstdFlags) }()
			SetQuotaCheck(func(context.Context, string, []string) (bool, string, error) { return true, "", nil })
			SetQuotaRefund(func(context.Context, string) (bool, error) { return false, tc.err })
			Register(&Command{Name: "unduh", IsPrefix: true, Exec: func(ctx context.Context, _ *clients.Client, m *message.Message, _ config.Config) {
				m.Fail(ctx, "Gagal mengunduh.", context.DeadlineExceeded)
			}})
			CommandExec(t.Context(), nil, outcomeMessage(".unduh"), config.Config{Prefix: "."})
			if got := output.String(); got != tc.want {
				t.Errorf("logged %q, want %q", got, tc.want)
			}
		})
	}
}
