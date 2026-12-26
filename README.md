# azzuraphp

**Bahasa Indonesia** · [English](README.en.md)

[![Uji dan rilis](https://github.com/dypras666/azzuraphp/actions/workflows/rilis.yml/badge.svg)](https://github.com/dypras666/azzuraphp/actions/workflows/rilis.yml)

Pelayan aplikasi PHP untuk STB arm64 dan server kecil, tanpa nginx dan tanpa container.

azzuraphp menjawab pengunjung, mengirim berkas statis, dan menyalakan PHP-FPM. Pekerja PHP hanya ada selama dibutuhkan.

## Cara kerja

1. **Berkas statis** di folder web dikirim langsung.
2. **Alamat lain** dikerjakan PHP: skrip `.php` yang diminta, atau `index.php` di folder web kalau tidak ada berkasnya. Kalau ada `.htaccess`, aturan di dalamnya diikuti.
3. **Pekerja PHP** dinyalakan saat ada permintaan dan dihentikan setelah satu menit menganggur. Permintaan yang belum kebagian pekerja antre menurut urutan datangnya.
4. **Kiriman besar** ditaruh di disk sampai lengkap, baru diserahkan ke PHP. Pengunjung yang lambat mengirim tidak menahan pekerja. Unduhan besar yang dibuat PHP tetap memakai satu pekerja selama diunduh.

Yang tidak pernah dikirim ke pengunjung: berkas berawalan titik seperti `.env` dan `.git`, salinan kode seperti `config.php.bak`, skrip PHP di folder `vendor`, serta `composer.json`, `composer.lock`, dan `auth.json` milik Composer.

OPcache menyala. `memory_limit` dan ukuran OPcache dihitung dari jatah RAM aplikasinya. Galat PHP masuk log, tidak terlihat pengunjung.

Pelayannya memakai satu inti CPU untuk tiap delapan pekerja, karena kerja beratnya ada di PHP. Jumlah lain bisa diisi lewat variabel `GOMAXPROCS`.

## Hasil ukur

Aplikasi kasir PHP 8.3 dengan MariaDB di STB HG680P (4 inti Cortex-A53, RAM 2 GB). Pembandingnya nginx dan PHP-FPM di mesin yang sama, nginx di depan azzuraphp, dan image `serversideup/php:8.3-fpm-nginx-alpine` di Podman. Versi PHP dan jumlah pekerjanya sama.

<p>
<img src="uji/grafik/laju.svg" alt="Permintaan yang dilayani" width="410">
<img src="uji/grafik/p95.svg" alt="Waktu jawab, 95% tercepat" width="410">
<img src="uji/grafik/ram.svg" alt="RAM" width="410">
<img src="uji/grafik/cpu.svg" alt="CPU server web dan PHP" width="410">
</p>

Grafik lain, tabel angka, dan syarat ujinya ada di [uji/hasil.md](uji/hasil.md).

## .htaccess

`.htaccess` di folder web dan di semua folder di bawahnya diikuti. Perubahannya terbaca paling lama satu detik kemudian, tanpa menyalakan ulang.

| Untuk | Yang didukung |
|---|---|
| Alamat cantik | `RewriteEngine`, `RewriteRule`, `RewriteCond`, `RewriteBase`, `RewriteOptions`, `FallbackResource`, `DirectoryIndex`, `DirectorySlash` |
| Pengalihan | `Redirect`, `RedirectMatch`, `RedirectPermanent`, `RedirectTemp` |
| Hak akses | `Require`, `<RequireAll>`, `<RequireAny>`, `<RequireNone>`, `Order`, `Allow`, `Deny`, `Satisfy`, `SSLRequireSSL` |
| Folder bersandi | `AuthType Basic`, `AuthName`, `AuthUserFile` |
| Halaman galat | `ErrorDocument` |
| Kepala jawaban | `Header`, `RequestHeader`, `ExpiresActive`, `ExpiresByType`, `ExpiresDefault` |
| Jenis berkas | `AddType`, `ForceType`, `AddCharset`, `AddDefaultCharset`, `AddEncoding` |
| Variabel dan setelan PHP | `SetEnv`, `UnsetEnv`, `PassEnv`, `SetEnvIf`, `BrowserMatch`, `php_value`, `php_flag` |
| Bagian bersyarat | `<Files>`, `<FilesMatch>`, `<Limit>`, `<LimitExcept>`, `<IfModule>`, `<IfDefine>`, `<IfVersion>` |

WordPress menulis `.htaccess`-nya sendiri saat alamat cantiknya disimpan, sama seperti di Apache.

Hasilnya dicocokkan dengan Apache 2.4 lewat 100 lebih contoh aturan di [htaccess.txt](src/testdata/htaccess.txt), termasuk aturan bawaan WordPress, Laravel, CodeIgniter, Symfony, Joomla, dan Drupal. Yang sengaja dibedakan dicatat di sana beserta alasannya. Yang paling terasa:

- Perintah yang belum didukung dilewati dan dicatat di log. Perintah yang salah tulis membuat foldernya berstatus 500, sama seperti di Apache.
- Hanya berkas `.php` yang dijalankan. Akhiran lain yang didaftarkan sebagai PHP, misalnya `.html`, ditutup supaya kodenya tidak terkirim mentah.
- Tanpa `RewriteRule`, alamat yang tidak ada berkasnya tetap diserahkan ke `index.php`.
- Pola yang terlalu rumit untuk diperiksa sampai selesai, biasanya karena alamatnya ribuan huruf, dijawab dengan status 500 supaya larangannya tidak terlewati. Batas di Apache lebih longgar, dan pola yang melewatinya dianggap tidak cocok.

## Pasang

Butuh PHP-FPM di mesin yang sama, misalnya dari `apt install php-fpm`. Biner untuk Linux arm64 dan amd64 ada di [halaman rilis](https://github.com/dypras666/azzuraphp/releases):

```sh
curl -fLO https://github.com/dypras666/azzuraphp/releases/latest/download/azzuraphp-linux-arm64
curl -fLO https://github.com/dypras666/azzuraphp/releases/latest/download/SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS
sudo install -m 755 azzuraphp-linux-arm64 /usr/local/bin/azzuraphp
```

Sebaiknya pakai PHP yang terbit sejak 19 November 2026, yaitu mulai 8.2.36, 8.3.37, 8.4.28, atau 8.5.13. Versi sebelumnya rentan CVE-2026-129289, jadi setiap permintaan yang membawa kiriman memakai sambungan baru ke PHP. Itu aman, tetapi CPU-nya lebih banyak.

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
StateDirectory=toko
ExecStart=/usr/local/bin/azzuraphp -port 8080 -memori 256 -kerja /var/lib/toko /srv/toko
MemoryMax=256M
KillMode=mixed
Restart=always

[Install]
WantedBy=multi-user.target
```

Dengan `KillMode=mixed`, permintaan yang sedang dikerjakan diselesaikan dulu sebelum layanannya berhenti. Variabel lingkungan di layanannya bisa dibaca PHP lewat `getenv()` dan `$_ENV`.

Kalau MariaDB atau MySQL ada di mesin yang sama, isi alamat databasenya dengan `localhost`, bukan `127.0.0.1`. PHP lalu memakai soket Unix. Di aplikasi kasir tadi, CPU seluruh aplikasinya turun 13 sampai 15%.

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
| `-kerja` | folder sementara di `/tmp` | Tempat sesi dan unggahan sementara. Isi supaya sesi tidak hilang saat dimulai ulang, dan supaya unggahan besar tidak memakan RAM di sistem yang `/tmp`-nya ada di RAM |
| `-d nama=nilai` | | Setelan php.ini tambahan, boleh diulang |

Setelan PHP juga bisa ditulis di berkas `.user.ini` di folder webnya.

Batas lain yang sudah tetap:

- Satu permintaan membawa paling banyak 32 KB alamat, kuki, dan kepala lain.
- Kalau semua pekerja sibuk, 256 permintaan berikutnya antre paling lama satu menit.
- Satu permintaan PHP berjalan paling lama lima menit, termasuk waktu mengirim jawabannya dan pekerjaan sesudah `fastcgi_finish_request()`. Pekerjaan yang lebih lama sebaiknya dijalankan lewat cron. Pengecualiannya `wp-cron.php` milik WordPress.
- Kiriman diputus kalau berhenti mengalir selama satu menit.
- Semua kiriman yang sedang ditampung di disk paling banyak empat kali angka `-unggah`. Lebih dari itu dijawab dengan status 503.
- Kepala jawaban dari PHP, termasuk kukinya, paling banyak 32 KB. Lebih dari itu dijawab dengan status 502.
- Sambungan yang terbuka bersamaan paling banyak dua kali angka `-memori`, misalnya 512 untuk 256 MB. Kalau penuh, yang sedang menganggur diputus lebih dulu.

Folder webnya sebaiknya ada di penyimpanan mesin itu sendiri. Kalau ada di NAS atau disk yang tidur, semua pengunjung ikut menunggu sampai disknya menjawab.

Di belakang Cloudflare Tunnel, alamat pengunjung dan HTTPS dibaca dari `CF-Connecting-IP` dan `X-Forwarded-Proto`. Keduanya hanya dipercaya kalau datang dari mesin yang sama.

## Yang belum didukung

- Di `.htaccess`: `<If>`, `Require expr`, `AuthType Digest`, `AuthGroupFile`, `AuthMerging`, `Options MultiViews`, dan `RewriteRule` dengan tanda `P`.
- `X-Accel-Redirect`, `X-Sendfile`, dan WebSocket.
- Pemadatan gzip. Di belakang Cloudflare, pemadatan dikerjakan Cloudflare.

## Membangun dan menguji

`sh bangun.sh` menguji lalu membuat biner arm64 dan amd64 di folder `dist`. Butuh Go 1.27, tanpa pustaka luar.

Uji dengan PHP-FPM sungguhan ikut jalan kalau PHP-FPM ada di mesinnya. GitHub menjalankannya di mesin arm64 setiap ada perubahan. Untuk memilih PHP-FPM lain:

```sh
UJI_FPM=/usr/sbin/php-fpm8.3 go test ./src
```

Kalau `UJI_HTTPD` berisi letak program Apache, misalnya `/usr/sbin/apache2`, semua contoh aturan `.htaccess` dijalankan juga di Apache lalu hasilnya dibandingkan.

## Tanya jawab

Punya pertanyaan? Tulis di [Q&A](https://github.com/dypras666/azzuraphp/discussions/categories/q-a). Kalau menemukan kesalahan, laporkan di [Issues](https://github.com/dypras666/azzuraphp/issues).
