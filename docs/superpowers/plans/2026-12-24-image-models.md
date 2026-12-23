# Memilih Model Gambar — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** User memilih model gambar dengan `.model` atau opsi `--<model>` di `.img`.

**Architecture:** API Modal mendapat katalog model, tiga workflow, dan endpoint daftar tanpa GPU. Klien `internal/service/comfyui` membaca daftar itu. Handler menggabungkan daftar, pilihan tersimpan, dan opsi sekali pakai.

**Tech Stack:** Python 3.12 + Modal + ComfyUI; Go 1.26, sqlx.

**Spec:** `docs/superpowers/specs/2026-12-24-image-models-design.md`

## Global Constraints

- Branch `feat/image-models` dari `origin/main`. Commit diakhiri `Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>`.
- Alamat workspace Modal dan token tidak boleh masuk repo atau log.
- API baru harus tetap melayani bot v376 (permintaan tanpa `model`).
- `comfyui_api.py` lama disalin dulu, dan API baru diuji dengan `modal serve` sebelum `modal deploy`.

## Review Focus

1. **Daftar model tidak bisa dibuka.** `.img` biasa tetap jalan (Task 3 `TestImageWorksWithoutModelList`).
2. **Prompt berisi perintah untuk penerjemah tag.** Tag ikut diperiksa (Task 3 `TestTagsAreCheckedWithThePrompt`).
3. **HP mengubah `--anime` menjadi `—anime`** (Task 3 `TestParseImageRequest`).
4. **Model tersimpan sudah dihapus dari Modal.** Kembali ke bawaan (Task 3 `TestSavedModelThatDisappeared`).
5. **Nomor dan LID orang yang sama.** Pilihan tetap ditemukan (Task 2 `TestImageModelAcrossAliases`).

---

### Task 1: API Modal

**Files:** Modify `~/Documents/Modal/comfyui_api.py`; Create `~/Documents/Modal/tes_model.py`

**Interfaces — Produces:** `POST` menerima `model`; `GET` endpoint `models` membalas `{"models":[{"name","description","prompt_style"}]}` dengan `prompt_style` `kalimat` atau `tag`.

- [ ] Tes: validasi isi permintaan, setiap workflow hanya merujuk node dan berkas yang ada, model bawaan sama dengan workflow lama, tag Animagine dan kurung.
- [ ] RED, implementasi, GREEN: `python -m unittest tes_model`
- [ ] Unduh berkas (`modal run`), uji tiga model lewat `modal serve`, ukur ganti model, lalu `modal deploy`.

### Task 2: Klien dan penyimpanan pilihan

**Files:** Modify `internal/service/comfyui/client.go`; Create `internal/infra/store/image_model.go`; tes masing-masing

**Interfaces — Produces:** `comfyui.New(baseURL, modelsURL, tokenID, tokenSecret string, timeout time.Duration)`; `Generate(ctx, comfyui.Request{Model, Prompt string; Width, Height int})`; `Models(ctx) ([]comfyui.Model, error)` dengan `Model{Name, Description, PromptStyle string}`; `store.ImageModel(ctx, aliases ...string) (string, error)`; `store.SetImageModel(ctx, model, jid string, aliases ...string) error`.

- [ ] RED, implementasi, GREEN: `go test ./internal/service/comfyui ./internal/infra/store`, termasuk PostgreSQL sekali pakai.

### Task 3: `.model` dan `.img --<model>`

**Files:** Modify `internal/handlers/image.go`, `image_test.go`, `image_integration_test.go`, `internal/infra/config/config.go`, `README.md`, `.env.sample`; Create `internal/handlers/image_model.go`, `image_model_test.go`

- [ ] Tes: opsi, daftar dan tampilan, simpan lewat nama atau nomor, daftar basi, pilihan hilang, pengubahan tag, pemeriksaan tag, keterangan gambar.
- [ ] RED, implementasi, GREEN: `go test ./internal/handlers`
- [ ] Tes integrasi pengubahan tag dengan AI sungguhan.

### Task 4: Pemeriksaan akhir

- [ ] `go vet`, `go test ./...`, `-race`, build, uji mutasi, pencarian rahasia, satu gambar per model lewat klien Go.
