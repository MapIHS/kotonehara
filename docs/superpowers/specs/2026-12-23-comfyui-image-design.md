# Gambar dari teks lewat WhatsApp (`.img`)

Tanggal: 2026-12-23 · Repo: kotonehara (bot). API gambar ada di luar repo (Modal, `comfyui_api.py`) dan tidak diubah.

## Tujuan

User bot bisa membuat gambar dari teks dengan satu perintah. Ini fitur hiburan untuk semua user. Kredit Modal milik owner bot, jadi pemakaiannya dibatasi per orang.

## Cakupan

**Termasuk**
- `.img <teks>`, alias `.gambar`. Hasil 1024×1024. `--tinggi` menghasilkan 832×1216, `--lebar` menghasilkan 1216×832.
- Batas gambar per hari (reset 00.00 WIB): gratis 3, premium 20, owner bebas. Hanya gambar yang sampai ke user yang dihitung.
- Kuota perintah harian yang sudah ada tetap berlaku untuk user gratis.
- Satu permintaan per orang dan maksimal 5 permintaan di seluruh bot.
- Pemeriksaan prompt oleh AI bot sebelum GPU dipakai.

**Tidak termasuk**
- Mengedit foto kiriman user, memilih model, seed, atau jumlah langkah.
- Gambar seksual, termasuk di grup yang NSFW-nya aktif.

**Dianggap gagal walaupun teknisnya jalan**
- Token Modal terkirim ke alamat lain, tercetak di log, atau masuk repo.
- Prompt yang belum diperiksa sampai ke GPU.
- Jatah harian berkurang padahal gambarnya tidak sampai.
- Permintaan gambar yang menumpuk membuat perintah lain macet.

## Pendekatan

- **A. Bot memanggil API Modal langsung** *(dipilih)*. API-nya sudah punya token, ukuran, dan balasan PNG. Tidak ada layanan lain yang perlu diubah.
- **B. Lewat Hararest.** Menambah satu lompatan. Router Heroku memutus permintaan setelah 30 detik, jadi butuh sistem job tambahan tanpa keuntungan untuk satu pemakai.
- **C. Mengubah API Modal menjadi job + polling.** Pola yang disarankan Modal untuk pekerjaan panjang, tetapi butuh deploy ulang API. Pengalihan 303 yang sudah ada menghasilkan hal yang sama untuk klien yang bisa mengikutinya.

## Perilaku API

- `POST` JSON `{prompt, width, height}` dengan header `Modal-Key` dan `Modal-Secret`. Balasan `200` berupa PNG.
- Permintaan yang lebih lama dari 150 detik dijawab `303` ke alamat hasil. Bot mengikutinya dengan `GET` selama alamatnya di origin yang sama, dan token ikut dikirim ke origin itu saja.
- Token kosong atau salah: `401`. Ukuran atau prompt tidak valid: `400`. Generate gagal: `500`.
- GPU mati 30 detik setelah permintaan terakhir, dan paling banyak satu container menyala, jadi permintaan diproses satu per satu.

## Aturan yang sudah diputuskan

- **Urutan:** baca opsi → ambil tempat di antrean → cek jatah → periksa prompt → beri tahu user → generate → kirim → catat pemakaian → lepas antrean. Jatah dicek setelah masuk antrean supaya dua pesan beruntun tidak lolos bersama.
- **Prompt:** maksimal 1000 karakter. Opsi yang tidak dikenal dibalas dengan contoh pemakaian. HP bisa mengubah `--` menjadi `—`, jadi keduanya diterima.
- **Pemeriksaan prompt:** ditolak kalau seksual atau telanjang, atau melecehkan, mempermalukan, atau memfitnah orang sungguhan. Prompt dikirim ke AI sebagai data, dan hanya jawaban persis `AMAN` yang meloloskan. AI mati atau jawabannya lain berarti gambar tidak dibuat.
- **Jatah gambar** disimpan di tabel `user_daily_images` dengan bentuk yang sama seperti `user_daily_usage`, ikut digabung saat identitas LID dan nomor disatukan. Kalau database error, gambar tidak dibuat (berbeda dari `QUOTA_FAIL_OPEN`, karena setiap gambar memakai kredit).
- **Batas waktu** satu gambar 5 menit, termasuk antrean dan nyala GPU. Terukur 2026-12-23: 42 detik saat GPU mati, 9–15 detik per gambar saat menyala.
- **Bot restart** saat gambar sedang dibuat: permintaan itu hilang, user diberi tahu untuk mengirim lagi, jatah tidak berkurang.
- **Log** memuat jenis kegagalan, tidak memuat prompt atau token.

## Konfigurasi

`COMFYUI_URL`, `COMFYUI_TOKEN_ID`, `COMFYUI_TOKEN_SECRET`. Kalau salah satunya kosong, `.img` membalas bahwa fiturnya belum dikonfigurasi.

## Batas yang diketahui

- Pemeriksaan melihat teks, bukan gambar hasil. Prompt yang tampak biasa bisa saja menghasilkan gambar yang tidak pantas.
- Batas biaya sebenarnya ada di workspace budget Modal, bukan di bot.
