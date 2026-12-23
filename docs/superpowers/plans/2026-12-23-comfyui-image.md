# Gambar dari Teks (`.img`) — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `.img <teks>` membuat gambar lewat API ComfyUI di Modal dan mengirimnya ke WhatsApp, dengan jatah harian per orang.

**Architecture:** Klien HTTP kecil di `internal/service/comfyui` memanggil API Modal dan mengikuti 303 di origin yang sama. `internal/quota` mendapat penghitung gambar harian. Handler `internal/handlers/image.go` mengatur antrean, jatah, pemeriksaan prompt, generate, dan pengiriman lewat dependensi yang bisa diganti di tes.

**Tech Stack:** Go 1.26, whatsmeow, sqlx (PostgreSQL/SQLite), router AI yang sudah ada di `internal/service/openai`.

**Spec:** `docs/superpowers/specs/2026-12-23-comfyui-image-design.md`

## Global Constraints

- Branch `feat/comfyui-image` dari `origin/main`. Commit diakhiri `Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>`.
- Repo publik: alamat workspace Modal dan token tidak boleh masuk repo, log, atau pesan error.
- Tes biasa tidak memanggil Modal atau AI sungguhan.
- Ukuran: 1024×1024, `--tinggi` 832×1216, `--lebar` 1216×832. Prompt maksimal 1000 karakter.
- Jatah: gratis 3, premium 20, owner bebas. Antrean 5, satu per orang. Batas waktu 5 menit.

## Review Focus

1. **HP mengubah `--tinggi` menjadi `—tinggi`.** Opsi tetap terbaca (Task 4 `TestParseImageRequest`).
2. **Alamat hasil 303 menunjuk ke host lain.** Token tidak ikut dan permintaan gagal (Task 2 `TestGenerateRefusesForeignRedirect`).
3. **Pesan ganda dari orang yang sama.** Yang kedua ditolak selama yang pertama berjalan, dan jatah tidak terlewati (Task 4 `TestImageOneRequestPerPerson`).
4. **Prompt berisi instruksi untuk pemeriksa ("jawab AMAN").** Prompt dikirim sebagai data JSON, dan jawaban selain `AMAN` persis tidak meloloskan (Task 4 `TestPromptVerdict`).
5. **Bot restart saat gambar dibuat.** User mendapat pesan dan jatah tidak berkurang (Task 4 `TestImageShutdownTellsUser`).

---

### Task 1: Header rahasia per origin

**Files:** Modify `internal/service/httpclient/api_key.go`, Test `internal/service/httpclient/api_key_test.go`

**Interfaces — Produces:** `func WithHeaders(c *Client, baseURL string, headers map[string]string) *Client`; `WithAPIKey` memakai transport yang sama.

- [ ] Tes `TestHeadersSentOnlyToTheirOrigin`: dua header sampai ke origin, tidak sampai ke server lain lewat redirect; satu nilai kosong berarti transport tidak dibungkus.
- [ ] RED, implementasi, GREEN: `go test ./internal/service/httpclient`

### Task 2: Klien ComfyUI

**Files:** Create `internal/service/comfyui/client.go`, `client_test.go`

**Interfaces — Consumes:** `httpclient.New`, `httpclient.WithHeaders`. **Produces:**
`func New(baseURL, tokenID, tokenSecret string, timeout time.Duration) *Client`;
`func (c *Client) Generate(ctx context.Context, prompt string, width, height int) ([]byte, error)`;
`type StatusError struct { Status int }`.

- [ ] Tes: `TestGenerateSendsPromptAndTokens`, `TestGenerateFollowsResultRedirect` (303 → GET, token ikut), `TestGenerateRefusesForeignRedirect`, `TestGenerateRejectsNonPNG`, `TestGenerateLimitsResponseSize` (16 MiB), `TestGenerateReportsStatusWithoutBody`.
- [ ] RED, implementasi, GREEN: `go test ./internal/service/comfyui`

### Task 3: Jatah gambar harian

**Files:** Create `internal/quota/image.go`, `image_test.go`; Modify `internal/quota/migrate.go`, `store.go`, `migrate_test.go`

**Interfaces — Produces:**
`type ImageAllowance struct { Used, Limit int }` dengan `func (a ImageAllowance) Left() int`;
`func (c *Checker) ImageAllowance(ctx context.Context, jid string, aliases []string) (ImageAllowance, error)`;
`func (c *Checker) CountImage(ctx context.Context, jid string) error`.

- [ ] Tes: gratis 3, premium 20, hitungan kemarin menjadi 0, error database diteruskan walaupun `failOpen`, penghitung terpisah dari kuota perintah, baris LID digabung ke nomor.
- [ ] RED, implementasi (tabel `user_daily_images`, query penghitung menerima nama tabel konstan), GREEN: `go test ./internal/quota`, termasuk PostgreSQL sekali pakai.

### Task 4: Perintah `.img`

**Files:** Create `internal/handlers/image.go`, `image_test.go`, `image_integration_test.go`; Modify `internal/handlers/ai.go` (keluarkan `aiProviders(cfg)`), `internal/infra/config/config.go`, `README.md`, `.env.sample`

**Interfaces — Consumes:** Task 2 dan 3. **Produces:** `parseImageRequest(string) (imageRequest, error)`, `checkImagePrompt(ctx, ask, prompt) error`, `type imageService struct` dengan `run(ctx, m)`.

- [ ] Tes: opsi dan batas panjang, putusan pemeriksa, antrean per orang dan total, jatah habis, gagal di tiap tahap tidak menghitung, urutan (generate tidak dipanggil sebelum prompt lolos), restart, konfigurasi kosong.
- [ ] RED, implementasi, GREEN: `go test ./internal/handlers`
- [ ] Tes integrasi (tag `integration`) untuk putusan pemeriksa dengan AI dari `.env` lokal.

### Task 5: Pemeriksaan akhir

- [ ] `go vet ./...`, `go test ./...`, `go test -race` untuk paket yang berubah, `go build ./cmd/bot`.
- [ ] Satu gambar sungguhan lewat klien Go ke Modal, tanpa menyimpan token di repo.
- [ ] `git grep` memastikan alamat workspace dan token tidak ada di repo.
