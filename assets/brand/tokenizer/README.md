# Logo Tokenizer

Simbol `[T]`: huruf T di dalam kurung siku, digambar dengan blok dan garis bayangan yang sama seperti huruf besar TOKENIZER di hero tokenizer.id.

## Filosofi

**T untuk token.** Token adalah satuan terkecil yang dibaca dan dibayar dari setiap model AI. Pelanggan Tokenizer membeli, memakai, dan memantau token, jadi huruf T di tengah adalah produknya.

**Kurung siku untuk gateway.** Semua request masuk lewat satu pintu, lalu diteruskan ke model yang dipilih. Kurung siku adalah pintu itu: batas yang jelas antara aplikasi pelanggan dan banyak penyedia di belakangnya. Bentuknya sama dengan tombol `[ masuk ]` di header situs.

**`[T]` dibaca sebagai daftar token.** Di Swift dan Haskell, `[T]` berarti daftar berisi nilai bertipe T. Tokenizer memecah teks menjadi daftar token, jadi simbolnya sekaligus menuliskan apa yang dikerjakan sebuah tokenizer.

**Gaya terminal.** Blok dan garis bayangannya memakai aturan yang sama dengan huruf hero (`██` dan `┐ │ ┘`), sehingga logo, hero, dan antarmuka berbentuk ASCII terasa satu keluarga.

## Isi folder

| Folder | Isi | Dipakai untuk |
|---|---|---|
| `svg/` | Master vektor | Desain, cetak, dan sumber semua file lain |
| `png/` | Simbol 512 dan 1024 px, lockup 2000 dan 1200 px, latar transparan | Dokumen, presentasi, media sosial |
| `web/` | `favicon.svg`, `favicon.ico`, favicon PNG 16/32/48, ikon aplikasi 180/192/512, `site.webmanifest`, `og-image.png` | Situs. Salinannya ada di `frontend/public/` |
| `wordmark.json` | Kata "Tokenizer" yang sudah diubah menjadi kurva | Dibaca oleh skrip pembuat |
| `tokenizer-mark.py` | Skrip pembuat semua SVG | Jalankan `python3 tokenizer-mark.py` setelah mengubah geometri |

### File SVG

| File | Keterangan |
|---|---|
| `tokenizer-mark.svg` | Simbol hitam, garis bayangan tipis. Untuk 64 px ke atas |
| `tokenizer-mark-white.svg` | Simbol putih untuk latar gelap |
| `tokenizer-mark-ink-dark.svg` / `-ink-light.svg` | Simbol dalam warna tinta situs, mode gelap dan terang |
| `tokenizer-mark-small.svg` | Garis bayangan lebih tebal (tepat 1 px di 32 px). Untuk 20 sampai 63 px |
| `tokenizer-mark-16.svg` | Tanpa garis bayangan. Untuk di bawah 20 px |
| `tokenizer-lockup*.svg` | Simbol dan tulisan "Tokenizer" berdampingan, dalam empat warna |
| `tokenizer-lockup-stacked*.svg` | Simbol di atas tulisan, untuk ruang sempit dan persegi |
| `tokenizer-favicon.svg` | Simbol terang di kotak gelap. Sama dengan `frontend/public/favicon.svg` |
| `tokenizer-app-icon.svg` | Master ikon aplikasi |

Di situs, simbol digambar oleh `frontend/src/components/tk/TkLogo.tsx`, yang memilih potongan sesuai ukuran secara otomatis.

## Token desain

### Warna

Logo selalu satu warna. Pakai warna tinta yang berlawanan dengan latarnya.

| Token | Nilai | Dipakai |
|---|---|---|
| `--tk-paper` gelap | `#0f0f0e` | Latar mode gelap, kotak favicon dan ikon aplikasi |
| `--tk-ink` gelap | `#ecebe5` | Logo di latar gelap |
| `--tk-paper` terang | `#f5f3ec` | Latar mode terang |
| `--tk-ink` terang | `#1a1915` | Logo di latar terang |
| `--tk-accent` | `#85b6f7` gelap, `#095bb9` terang | Tautan dan tanda `$`. Bukan untuk logo |

Hitam `#000000` dan putih `#ffffff` boleh dipakai di luar situs, misalnya untuk cetak atau stempel.

### Huruf

| Peran | Font | Pengaturan |
|---|---|---|
| Wordmark "Tokenizer" | Hanken Grotesk | Tebal 600, jarak huruf -0.02em, kapital di awal |
| Teks terminal, menu, label `$` | Commit Mono | Tebal 400 sampai 500 |

Di file SVG dan PNG, wordmark sudah berupa kurva, jadi tidak butuh font terpasang.

### Grid

- Simbol berada di kotak 256 unit, di atas grid 9 × 7 sel. Satu sel = 24 unit.
- Garis bayangan bergeser setengah sel (12 unit) ke kanan dan ke bawah, seperti `┐ │ ┘` pada huruf hero.
- Semua koordinat kelipatan 8, sehingga di ukuran 32 px setiap tepi jatuh tepat di satu piksel.
- Di lockup horizontal, tinggi huruf kapital wordmark sama dengan tinggi T di dalam kurung, dan garis dasarnya sejajar dengan kaki T.

## Aturan pakai

**Ruang kosong.** Sisakan minimal satu sel di sekeliling logo. Satu sel sama dengan lebar batang T.

**Ukuran minimum.**

| Bentuk | Minimum |
|---|---|
| Simbol dengan garis bayangan | 20 px (potongan `small` sampai 63 px) |
| Simbol tanpa garis bayangan | 16 px |
| Lockup horizontal | Lebar 120 px |
| Lockup bertumpuk | Lebar 80 px |

**Jangan:**
- memberi warna lain pada sebagian logo, misalnya T biru dengan kurung putih;
- memberi gradien, bayangan lembut, cahaya, atau efek 3D;
- memutar, memiringkan, atau meregangkan logo;
- membuang garis bayangan di ukuran 64 px ke atas, atau memakainya di bawah 20 px;
- mengganti kurung siku dengan kurung lain;
- menulis ulang "Tokenizer" dengan font lain di samping simbol. Pakai file lockup.

## Ikon web dan pratinjau link

- `favicon.svg` dan `favicon.ico` memakai potongan tanpa garis bayangan di kotak gelap, karena tab browser hanya 16 sampai 32 px.
- Ikon aplikasi (180, 192, 512, dan maskable 512) memakai potongan `small` di kotak gelap.
- `og-image.png` (1200 × 630) muncul saat link tokenizer.id dibagikan. Sumbernya `web/og-image.html`. Ubah teksnya di sana lalu ambil screenshot di ukuran 1200 × 630.

## Catatan

- Merek dagang belum diperiksa. Lakukan pencarian merek sebelum logo didaftarkan atau dicetak dalam jumlah besar.
- Hanken Grotesk dan Commit Mono berlisensi SIL Open Font License, yang mengizinkan pemakaian untuk logo.
