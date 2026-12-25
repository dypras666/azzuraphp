# azzuraphp

[![Uji dan rilis](https://github.com/dypras666/azzuraphp/actions/workflows/rilis.yml/badge.svg)](https://github.com/dypras666/azzuraphp/actions/workflows/rilis.yml)

Pelayan aplikasi PHP untuk STB arm64 dan server kecil, tanpa nginx dan tanpa container.

azzuraphp menjawab pengunjung, mengirim berkas statis, dan menyalakan PHP-FPM. Pekerja PHP hanya ada selama dibutuhkan.

## Cara kerja

1. **Berkas statis** di folder web dikirim langsung.
2. **Alamat lain** dikerjakan PHP: skrip `.php` yang diminta, atau `index.php` di folder web kalau tidak ada berkasnya.
3. **Pekerja PHP** dinyalakan saat ada permintaan dan dihentikan setelah satu menit menganggur. Permintaan yang belum kebagian pekerja antre di azzuraphp.
4. **Kiriman besar** ditaruh di disk sampai lengkap, baru diserahkan ke PHP. Pengunjung yang sambungannya lambat tidak menahan pekerja.

Yang tidak pernah dikirim ke pengunjung: berkas berawalan titik seperti `.env` dan `.git`, salinan kode seperti `config.php.bak`, dan skrip PHP di folder `vendor`.

OPcache menyala. `memory_limit` dan ukuran OPcache dihitung dari jatah RAM aplikasinya. Galat PHP masuk log, tidak terlihat pengunjung.

## Pasang

Butuh PHP-FPM di mesin yang sama, misalnya dari `apt install php-fpm`. Biner untuk Linux arm64 dan amd64 ada di [halaman rilis](https://github.com/dypras666/azzuraphp/releases):

```sh
curl -fLO https://github.com/dypras666/azzuraphp/releases/latest/download/azzuraphp-linux-arm64
curl -fLO https://github.com/dypras666/azzuraphp/releases/latest/download/SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS
sudo install -m 755 azzuraphp-linux-arm64 /usr/local/bin/azzuraphp
```

## Menjalankan

```sh
azzuraphp -port 8080 /srv/toko
```

Kalau di foldernya ada `public/index.php`, hanya folder `public` yang dibuka ke pengunjung. Folder lain bisa dipilih dengan `-web`.

Contoh layanan systemd:

```ini
[Service]
User=toko
Environment=TZ=Asia/Jakarta
ExecStart=/usr/local/bin/azzuraphp -port 8080 -memori 256 /srv/toko
MemoryMax=256M
KillMode=mixed
Restart=always

[Install]
WantedBy=multi-user.target
```

Dengan `KillMode=mixed`, permintaan yang sedang dikerjakan diselesaikan dulu sebelum layanannya berhenti. Variabel lingkungan di layanannya bisa dibaca PHP lewat `getenv()` dan `$_ENV`.

## Pilihan

| Pilihan | Bawaan | Arti |
|---|---|---|
| `-port` | isi `PORT`, atau `8080` | Port yang didengarkan |
| `-alamat` | semua alamat | Alamat yang didengarkan |
| `-web` | `public`, atau folder aplikasinya | Folder yang dibuka ke pengunjung |
| `-pekerja` | `4` | Permintaan PHP yang dikerjakan bersamaan, paling banyak 256 |
| `-memori` | `256` | Jatah RAM aplikasinya (MB), untuk menghitung `memory_limit` dan OPcache |
| `-unggah` | `100` | Kiriman terbesar (MB) |
| `-fpm` | dicari di `PATH` dan `/usr/sbin` | Program PHP-FPM |
| `-kerja` | folder sementara | Tempat sesi dan unggahan sementara. Isi supaya sesi tidak hilang saat dimulai ulang |
| `-d nama=nilai` | | Setelan php.ini tambahan, boleh diulang |

Setelan PHP juga bisa ditulis di berkas `.user.ini` di folder webnya.

Di belakang Cloudflare Tunnel, alamat pengunjung dan HTTPS dibaca dari `CF-Connecting-IP` dan `X-Forwarded-Proto`. Keduanya hanya dipercaya kalau datang dari mesin yang sama.

## Yang belum didukung

- `.htaccess`. Alamat yang tidak ada berkasnya selalu diserahkan ke `index.php`.
- `X-Accel-Redirect`, `X-Sendfile`, dan WebSocket.
- Pemadatan gzip. Di belakang Cloudflare, pemadatan dikerjakan Cloudflare.

## Membangun dan menguji

`sh bangun.sh` menguji lalu membuat biner arm64 dan amd64 di folder `dist`. Butuh Go 1.27, tanpa pustaka luar.

Uji dengan PHP-FPM sungguhan ikut jalan kalau PHP-FPM ada di mesinnya. GitHub menjalankannya di mesin arm64 setiap ada perubahan. Untuk memilih PHP-FPM lain:

```sh
UJI_FPM=/usr/sbin/php-fpm8.3 go test ./src
```
