# Memilih model gambar untuk `.img`

Tanggal: 2026-12-24 · Repo: kotonehara (bot) dan API Modal (`comfyui_api.py`, di luar repo). Lanjutan dari `2026-12-23-comfyui-image-design.md`.

## Tujuan

User memilih sendiri model gambarnya dari daftar yang tersedia, seperti memilih model di ComfyUI.

## Cakupan

**Termasuk**
- Tiga model: `realistis` (Z-Image Turbo, bawaan), `flux` (FLUX.2 klein 4B distilled), `anime` (Animagine XL 4.0 opt).
- `.model` menampilkan daftar dan pilihan saat ini. `.model anime` atau `.model 3` menyimpan pilihan per orang, berlaku di semua chat.
- `.img <teks> --anime` memakai model itu sekali saja.

**Tidak termasuk:** LoRA, seed, jumlah langkah, edit foto, model dengan lisensi non-komersial (Anima), dan Qwen-Image (sekitar 30 GB, tidak muat utuh di GPU 24 GB).

**Dianggap gagal walaupun teknisnya jalan**
- `.img` tanpa pilihan model berhenti jalan karena daftar model tidak bisa dibuka.
- Prompt yang sampai ke GPU berbeda dari yang diperiksa.
- User memilih satu model tetapi gambarnya dibuat dengan model lain tanpa diberi tahu.

## Pendekatan

- **A. Bot membaca daftar model dari API Modal** *(dipilih)*. Menambah model cukup di Modal. Butuh satu endpoint kecil tanpa GPU dan satu config baru.
- **B. Daftar model ditulis di bot.** Lebih sederhana, tetapi setiap model baru butuh rilis bot dan kedua daftar bisa berbeda.
- **C. User mengirim nama berkas model atau workflow sendiri.** Paling mirip ComfyUI, tetapi membuka jalan untuk memakai GPU tanpa batas dan sulit dijaga.

## Aturan

- **Endpoint daftar:** `GET` dengan token yang sama, balasan `{"models":[{"name","description","prompt_style"}]}`. Yang pertama adalah model bawaan. Endpoint ini tidak menyalakan GPU.
- **Permintaan gambar** boleh memuat `model`. Tanpa `model`, API memakai model bawaan, jadi bot versi lama tetap jalan. Nama yang tidak dikenal dijawab `400`.
- **Bot menyimpan daftar** 10 menit di memori. Kalau pembaruan gagal, daftar terakhir tetap dipakai. Kalau belum pernah berhasil, `.img` biasa tetap jalan dengan model bawaan, dan pilihan model lain dijawab "daftar model tidak bisa dibuka".
- **Pilihan yang modelnya sudah dihapus** dari Modal kembali ke bawaan.
- **`prompt_style: "tag"`** (Animagine): AI bot mengubah prompt menjadi tag bahasa Inggris. Pemeriksa menilai prompt asli dan tag bersama-sama, karena tag itulah yang sampai ke GPU. Kalau pengubahan gagal, gambar tidak dibuat.
- **Tag kualitas, tag `safe`, dan negative prompt** ditambahkan di API, bukan di bot.
- **Keterangan gambar** menyebut model yang dipakai. Jatah harian, antrean, dan aturan isi sama untuk semua model.
- **Pilihan disimpan** di tabel `user_image_models`, dicari lewat semua identitas user (nomor dan LID).

## Konfigurasi

`COMFYUI_MODELS_URL` di bot. Kalau kosong, `.img` tetap jalan dengan model bawaan dan `.model` menjawab belum dikonfigurasi.
