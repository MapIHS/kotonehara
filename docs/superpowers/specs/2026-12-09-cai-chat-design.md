# Chat karakter Character.AI dari WhatsApp

Tanggal: 2026-12-09 · Repo: kotonehara (bot) dan hararest (API)

## Tujuan

User bot bisa ngobrol dengan karakter Character.AI (c.ai) langsung dari WhatsApp: mencari karakter, memilih satu, lalu cukup mengirim pesan biasa tanpa command di setiap pesan.

Ini fitur hiburan. Ukuran berhasilnya: setelah memilih karakter, obrolan terasa seperti chat biasa. Tidak ada prefix yang perlu diketik dan balasan datang dalam beberapa detik.

## Cakupan

**Termasuk**
- Search karakter dengan kata kunci. `.cai` tanpa kata kunci menampilkan karakter trending.
- Memilih karakter dengan membalas angka.
- Mode karakter di chat pribadi: semua pesan teks yang bukan command diteruskan ke karakter.
- Grup: hanya reply ke pesan karakter yang diteruskan. Satu obrolan bersama per grup per karakter.
- Obrolan dengan karakter yang sama berlanjut (memakai `chat_id` c.ai yang sama), termasuk setelah bot restart.
- Keluar dari mode karakter, dan memulai ulang cerita dengan karakter yang sedang aktif.

**Tidak termasuk (untuk sekarang)**
- Gambar, stiker, voice note, atau TTS ke dan dari karakter.
- Memilih kandidat balasan lain (swipe), mengedit, atau menghapus turn.
- Membuat karakter baru, menu tombol/list WhatsApp, avatar karakter.
- Melihat atau mengekspor riwayat obrolan.

**Dianggap gagal walaupun teknisnya jalan**
- Bot meneruskan pesan biasa di grup yang bukan reply ke karakter.
- Balasan untuk satu obrolan muncul di obrolan lain. Event c.ai untuk semua obrolan datang di satu channel, jadi ini risiko nyata.
- Pesan user terkirim dua kali ke c.ai karena retry, sehingga karakter membalas dua kali.
- Command lain (`.yta`, `.rpg`, …) berhenti jalan saat mode karakter aktif.

## Batasan dan risiko

- **c.ai tidak punya API resmi.** Kode memakai API web internal `neo.character.ai` dan websocket Centrifuge yang sudah diuji di `Scrape/lib`. Kalau c.ai mengubahnya, fitur ini bisa putus kapan saja.
- **Satu akun untuk semua user.** Semua obrolan user tersimpan di akun c.ai pemilik token. Pemakaian otomatis oleh banyak orang melanggar ketentuan c.ai dan bisa membuat akunnya kena limit atau diblokir. Pakai akun c.ai terpisah, bukan akun pribadi. Kebijakan umur c.ai yang membatasi chat bebas untuk pengguna di bawah 18 tahun juga tidak bisa ditegakkan lewat satu akun bersama.
- **Router Heroku memutus permintaan setelah 30 detik.** Membuat obrolan dan menunggu balasan memakai job Hararest dan polling, sama seperti Google Lens. Tidak ada permintaan HTTP yang ditahan sampai balasan selesai.
- **Satu channel event per akun.** Semua event chat datang di `user#<uid>`. `collectReply` di `Scrape/lib/chat.mjs` belum memfilter `chat_id`. Hararest harus memisahkan event per `chat_id` dan menolak event dari obrolan lain.
- **Batas rate Hararest dibagi semua user bot.** Semua `/api` memakai `apiLimiter` (60 permintaan/menit per IP), dan semua permintaan bot datang dari satu IP. Kalau `/api/cai` memakai limit yang sama, obrolan yang ramai menghabiskan jatah semua fitur lain.
- Hararest dan bot masing-masing jalan di satu dyno. State yang harus bertahan saat restart disimpan di database bot.

## Pendekatan

Pilihan yang dipertimbangkan:
- **A. Modul c.ai di Hararest** *(dipilih)*. Kode `Scrape/lib` dipindahkan ke TypeScript, dan bot memanggilnya lewat klien Hararest dengan API key. Cocok dengan pembagian kerja yang sudah ada: semua scraper di Hararest, bot hanya antarmuka WhatsApp. Token c.ai cukup disimpan di Hararest. Kekurangannya ada satu lompatan tambahan, dan balasan yang sedang diproses gagal kalau Hararest restart.
- **B. Langsung di bot Go.** Lebih cepat dan tidak bergantung pada Hararest, tetapi protokol yang sudah terbukti jalan harus ditulis ulang dalam Go, dan token ikut masuk ke bot.
- **C. `Scrape` sebagai layanan sendiri.** Dibuang: dyno ketiga dengan biaya dan deploy tambahan tanpa kelebihan dibanding A.

## Alur yang sudah diputuskan

### Chat pribadi
```
User: .cai sukuna
Bot : Hasil "sukuna":
      1. Ryomen Sukuna · by xyz · 12jt chat
      2. Sukuna (JJK) · by abc · 3jt chat
      …
      Balas angka untuk memilih.
User: 1
Bot : *Ryomen Sukuna*
      Hmph. Siapa yang berani memanggilku?
User: halo                        ← pesan biasa, langsung ke karakter
Bot : *Ryomen Sukuna*
      …
User: .cai stop                   ← keluar dari mode karakter
```
- Selama mode karakter aktif, setiap pesan teks yang bukan command diteruskan ke karakter. Command lain tetap jalan normal.
- Di chat pribadi, angka boleh dikirim tanpa reply selama daftar hasil masih berlaku.
- `.cai <nama>` saat mode karakter aktif menampilkan hasil search baru. Memilih karakter lain mengganti karakter aktif. Obrolan lama per karakter tetap disimpan dan berlanjut kalau user kembali ke karakter itu.
- Mode karakter berhenti sendiri kalau user diam 24 jam.

### Grup
```
Andi: .cai gojo
Bot : 1. Satoru Gojo …  Balas angka untuk memilih.
Andi: (reply ke daftar) 1
Bot : *Satoru Gojo*
      Yo~ Ada yang butuh yang terkuat?
Budi: (reply ke pesan Gojo) lu bisa kalah ga?
Bot : *Satoru Gojo*
      …
```
- Pesan biasa di grup tidak pernah diteruskan. Hanya reply ke pesan karakter yang diteruskan.
- Memilih angka di grup harus dengan reply ke pesan daftar.
- Satu obrolan c.ai bersama per pasangan (grup, karakter). Siapa pun yang reply melanjutkan cerita yang sama. Pesan diteruskan sebagai `Nama: isi pesan` supaya karakter tahu siapa yang bicara.
- Beberapa karakter bisa aktif bersamaan di satu grup. Setiap reply diarahkan ke obrolan milik pesan yang di-reply.

### Command

| Command | Arti |
|---|---|
| `.cai` | Daftar karakter trending |
| `.cai <kata kunci>` | Search karakter |
| `.cai stop` | Keluar dari mode karakter (chat pribadi) |
| `.cai reset` | Mulai obrolan baru dengan karakter aktif (chat pribadi). Di grup, dipakai sebagai reply ke pesan karakter. |

## Rancangan teknis

### Hararest: `src/modules/cai`

**Klien c.ai**: port dari `Scrape/lib/http.mjs`, `ws.mjs`, dan `chat.mjs` ke TypeScript.
- REST lewat `neo.character.ai` dengan header `Authorization: Token <CAI_TOKEN>`.
- Satu websocket persisten per proses. Dibuka saat pertama dibutuhkan, menjawab ping, dan tersambung ulang otomatis kalau putus. Websocket berlangganan `user#<uid>`, dan `uid` diambil sekali dari `/user/` lalu di-cache.
- Event dipisahkan per `chat_id` (dari `turn.turn_key.chat_id`, atau `chat.chat_id` untuk `create_chat_response`). `neo_error` dicocokkan lewat `request_id` kalau ada. Penunggu hanya menerima event dari obrolannya sendiri.
- Balasan dianggap selesai saat kandidat utama `is_final`. Batas tunggu 90 detik. Kalau waktu habis dan sudah ada teks sebagian, teks sebagian itu dipakai.

**Config**: `CAI_TOKEN` opsional. Kalau kosong, semua endpoint `/api/cai` membalas 503 "Fitur c.ai belum dikonfigurasi."

**Endpoint** (di belakang `X-API-Key`, sama seperti `/api` lain):

| Endpoint | Cara kerja | Hasil |
|---|---|---|
| `GET /api/cai/characters?q=&limit=10` | sinkron | `{characters: [{id, name, title, author, interactions}]}`. `q` kosong berarti trending. |
| `POST /api/cai/chats` `{characterId}` | job | `{chatId, characterName, greeting}` |
| `POST /api/cai/chats/:chatId/messages` `{characterId, text}` | job, wajib `Idempotency-Key` | `{reply}` |

- Job memakai lane baru `'cai'` di `JobService` dengan batas sendiri, supaya antrean c.ai tidak menghambat media atau Lens. Usulan awal: 3 berjalan bersamaan, maksimal 12 dalam antrean.
- Fingerprint job mengikutkan `Idempotency-Key`, supaya pesan "halo" yang sama dari dua orang tidak digabung jadi satu job.
- `text` maksimal 2000 karakter.
- `/api/cai` dipasang **sebelum** `app.use('/api', apiLimiter, …)` dengan limiter sendiri: 240 permintaan/menit per klien, dengan kunci yang sama (`clientRateLimitKey`). Polling job tetap lewat `jobStatusLimiter` (360/menit, dibagi dengan job media). Batas per user di bot menjaga totalnya tetap di bawah angka ini. *(keputusanku)*
- Error c.ai dipetakan ke pesan tetap, mengikuti pola `publicError` di AVScan:
  - 429 → limit;
  - waktu habis → 504;
  - 401/403 dari c.ai → 503 "akun c.ai bermasalah" (detail hanya ke log);
  - filter konten c.ai → 422.

### Bot: `internal/cai` dan handler

**Tabel** (dibuat saat startup dengan `CREATE TABLE IF NOT EXISTS`, seperti `menfess`):
- `cai_active (owner TEXT PRIMARY KEY, character_id, character_name, updated_at)`: karakter aktif per user di chat pribadi. `owner` adalah identitas user (alias kanonis dari `m.Identity`).
- `cai_chats (scope TEXT, character_id TEXT, chat_id TEXT, character_name TEXT, updated_at, PRIMARY KEY(scope, character_id))`: `chat_id` c.ai per scope. `scope` berisi `user:<owner>` atau `group:<jid grup>`.
- `cai_messages (chat_jid TEXT, message_id TEXT, scope, character_id, created_at, PRIMARY KEY(chat_jid, message_id))`: ID pesan karakter yang dikirim bot di grup, untuk mengenali reply. Baris lebih tua dari 7 hari dihapus berkala.

**Daftar hasil search** disimpan di memori, per (chat, pengirim), selama 10 menit. Isinya ID karakter dan ID pesan daftar. Kalau bot restart, user cukup search lagi.

**Hook pesan biasa**: `handlers.HandleCAI` dipanggil di `internal/devices/device.go` setelah `CheckAFK`, untuk pesan yang **bukan** command (`!commands.CanHandle`). Urutannya:
1. Pesan dari bot sendiri, pesan tanpa teks, dan pesan yang diawali prefix command (misalnya salah ketik `.yt`) diabaikan. Untuk gambar dan video, hanya caption yang dipakai. *(keputusanku: salah ketik command tidak dikirim ke karakter)*
2. **Chat pribadi:**
   - Kalau ada daftar hasil yang masih berlaku dan pesannya angka 1–N, pilih karakter itu.
   - Kalau tidak, dan ada karakter aktif, teruskan pesan ke karakter.
3. **Grup:** hanya diproses kalau pesannya reply (stanza ID pesan yang dikutip).
   - Reply ke daftar hasil milik pengirim yang masih berlaku, berisi angka, berarti memilih karakter.
   - Reply ke pesan yang tercatat di `cai_messages` diteruskan ke obrolan scope itu sebagai `Nama: isi`.
4. Memilih karakter:
   - Kalau `cai_chats` sudah punya `chat_id` untuk scope dan karakter itu, obrolan dilanjutkan dan bot mengirim konfirmasi singkat.
   - Kalau belum, bot memanggil `POST /api/cai/chats`, menyimpan `chat_id`, lalu mengirim greeting.
   - Di chat pribadi, karakter itu juga menjadi `cai_active`.
5. Mengirim pesan:
   - `POST .../messages` dengan `Idempotency-Key` dari ID pesan WhatsApp user. Retry dari bot tidak menggandakan turn.
   - Lalu polling job sampai selesai dan reply ke pesan user dengan `*Nama Karakter*\n<balasan>`.
   - Di grup, ID pesan balasan dari `m.Reply` dicatat ke `cai_messages`.
6. Kalau Hararest membalas 404 untuk `chat_id` (obrolan dihapus di c.ai), bot membuat obrolan baru sekali, lalu mengirim ulang pesannya.

**Batas pemakaian**
- Satu pesan diproses bersamaan per scope. Pesan yang masuk saat karakter sedang membalas dijawab "Tunggu balasan sebelumnya dulu ya." dan tidak diteruskan.
- Maksimal 20 pesan per user per 10 menit di semua scope. Pesan ke karakter **gratis untuk semua user** dan tidak memotong kuota harian. Ini keputusan pemilik bot: satu obrolan bisa puluhan pesan, jadi memotong kuota akan menghabiskan kuota user gratis dalam beberapa menit. Command `.cai` (search) tetap terkena kuota dan cooldown seperti command lain.
- Mode karakter di chat pribadi berakhir setelah 24 jam tanpa pesan (dicek dari `cai_active.updated_at`).

- Fitur aktif di semua grup tanpa toggle per grup, karena hanya jalan lewat `.cai` dan reply ke pesan karakter. *(keputusanku)*

**Command** `.cai` didaftarkan seperti command lain (`internal/handlers/cai.go`) dan tetap melewati kuota dan cooldown yang sudah ada.

**Klien Hararest** di bot: `internal/service/api/cai.go`. Memakai pola `runMediaJob`/polling job data yang sudah ada (`google_lens.go`, `jobs.go`).

### Urutan rilis
1. Hararest: modul `cai` dan lane `'cai'` di-deploy lebih dulu. Endpoint menganggur sampai bot memakainya.
2. Set `CAI_TOKEN` di hara-rest dengan token akun c.ai **terpisah**.
3. Smoke test endpoint search, buat obrolan, dan kirim pesan dengan token itu.
4. Bot: tabel, handler, dan command `.cai`.

### Pengujian
- **Hararest:** klien c.ai diuji dengan websocket palsu. Kasus yang dicakup:
  - dua obrolan membalas bersamaan dan event-nya tidak tertukar;
  - koneksi ulang;
  - ping/pong;
  - batas waktu dengan teks sebagian;
  - `neo_error`;
  - Idempotency-Key yang sama menghasilkan satu job;
  - 503 tanpa token.
- **Bot:** routing di `HandleCAI`:
  - chat pribadi dengan dan tanpa karakter aktif;
  - angka saat daftar berlaku dan saat kedaluwarsa;
  - grup: pesan biasa diabaikan, reply ke karakter diteruskan sebagai `Nama: …`, reply ke pesan lain diabaikan;
  - command tetap jalan saat mode aktif;
  - satu pesan per scope;
  - batas 20 per 10 menit;
  - 24 jam tanpa pesan.
  - Tabel diuji di SQLite dan Postgres.
- **Tanpa c.ai sungguhan di CI.** Uji langsung dilakukan manual setelah token dipasang.

## Diserahkan ke pembangun
- Format teks daftar hasil (panjang judul, format jumlah chat), selama tetap bernomor 1–10 dan memuat nama serta pembuat.
- Nama dan lokasi file di dalam modul, mengikuti pola modul yang sudah ada.
- Strategi reconnect websocket (backoff), selama penunggu yang sedang aktif gagal dengan jelas dan tidak menggantung.
- Angka batas lane `'cai'`, dengan usulan awal di atas.
