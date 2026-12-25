# Hasil ukur

Aplikasi kasir PHP dengan MariaDB di STB HG680P: Amlogic S905X, 4 inti Cortex-A53, RAM 2 GB, Debian 13. Tiap angka adalah nilai tengah dari beberapa putaran yang dijalankan selang-seling. Tiap kelompok putaran mulai dari isi database yang sama.

|  | azzuraphp | nginx + PHP-FPM | nginx + azzuraphp | Container |
|---|---|---|---|---|
| Server web | azzuraphp 0.2.0 | nginx 1.26.3 | nginx 1.26.3 di depan azzuraphp 0.2.0 | nginx |
| PHP | 8.3.38, PHP-FPM | 8.3.38, PHP-FPM | 8.3.38, PHP-FPM | 8.3.38, PHP-FPM, image `serversideup/php:8.3-fpm-nginx-alpine` di Podman |
| Pekerja | paling banyak 6, dinyalakan saat dibutuhkan | paling banyak 6, dinyalakan saat dibutuhkan | paling banyak 6, dinyalakan saat dibutuhkan | 6, selalu menyala |
| OPcache | 128 MB | 128 MB | 128 MB | 256 MB |
| Database | MariaDB 11.8 di STB yang sama lewat soket Unix, sambungan tetap | MariaDB 11.8 di STB yang sama lewat soket Unix, sambungan tetap | MariaDB 11.8 di STB yang sama lewat soket Unix, sambungan tetap | MariaDB 11.8 di STB yang sama lewat jaringan container, sambungan tetap |
| Batas RAM | 512 MB | 512 MB | 512 MB | 512 MB |
| CPUWeight | 10 | 10 | 10 | 10 |

## Aplikasi kasir dengan MariaDB

<p>
<img src="grafik/laju.svg" alt="Permintaan yang dilayani" width="410">
<img src="grafik/struk.svg" alt="Penjualan yang tersimpan" width="410">
<img src="grafik/median.svg" alt="Waktu jawab, median" width="410">
<img src="grafik/p95.svg" alt="Waktu jawab, 95% tercepat" width="410">
<img src="grafik/cpu.svg" alt="CPU server web dan PHP" width="410">
<img src="grafik/cpu-web.svg" alt="CPU server webnya saja" width="410">
<img src="grafik/versi.svg" alt="CPU server webnya, 10 kasir serentak" width="410">
<img src="grafik/jalur-db.svg" alt="CPU menurut jalur database, 10 kasir" width="410">
<img src="grafik/bagi.svg" alt="Waktunya habis di mana, satu kasir" width="410">
</p>

<details>
<summary>Tabel angka</summary>

| Permintaan yang dilayani (per detik), menurut kasir serentak | 1 | 10 | 50 |
|---|---:|---:|---:|
| azzuraphp | 38,8 | 122 | 115 |
| nginx + PHP-FPM | 35,5 | 116 | 106 |
| nginx + azzuraphp | 36,6 | 113 | 110 |
| Container | 32,8 | 99,7 | 94,5 |
| azzuraphp, database lewat TCP | 33,8 | 110 | 106 |
| azzuraphp 0.1.0 | 34,3 | 106 | 96,7 |

| Penjualan yang tersimpan (struk per menit), menurut kasir serentak | 1 | 10 | 50 |
|---|---:|---:|---:|
| azzuraphp | 359 | 994 | 1.093 |
| nginx + PHP-FPM | 345 | 929 | 996 |
| nginx + azzuraphp | 351 | 913 | 1.023 |
| Container | 330 | 778 | 888 |
| azzuraphp, database lewat TCP | 334 | 877 | 996 |
| azzuraphp 0.1.0 | 337 | 828 | 922 |

| Waktu jawab, median (ms), menurut kasir serentak | 1 | 10 | 50 |
|---|---:|---:|---:|
| azzuraphp | 16,7 | 69,9 | 423 |
| nginx + PHP-FPM | 17,1 | 72,5 | 452 |
| nginx + azzuraphp | 17,4 | 76,3 | 440 |
| Container | 19,2 | 80,6 | 512 |
| azzuraphp, database lewat TCP | 18,4 | 77,2 | 460 |
| azzuraphp 0.1.0 | 18,8 | 82,7 | 500 |

| Waktu jawab, 95% tercepat (ms), menurut kasir serentak | 1 | 10 | 50 |
|---|---:|---:|---:|
| azzuraphp | 62 | 165 | 543 |
| nginx + PHP-FPM | 63,9 | 180 | 662 |
| nginx + azzuraphp | 63,2 | 176 | 566 |
| Container | 72,8 | 209 | 675 |
| azzuraphp, database lewat TCP | 71,2 | 187 | 578 |
| azzuraphp 0.1.0 | 70,3 | 186 | 655 |

| CPU server web dan PHP (ms per permintaan), menurut kasir serentak | 1 | 10 | 50 |
|---|---:|---:|---:|
| azzuraphp | 5,62 | 6,81 | 7,12 |
| nginx + PHP-FPM | 6,11 | 7,15 | 7,59 |
| nginx + azzuraphp | 6,21 | 7,39 | 7,86 |
| Container | 6,68 | 7,31 | 7,73 |
| azzuraphp, database lewat TCP | 6,48 | 7,79 | 8,36 |
| azzuraphp 0.1.0 | 7,41 | 9,21 | 9,95 |

| CPU server webnya saja (ms per permintaan), menurut kasir serentak | 1 | 10 | 50 |
|---|---:|---:|---:|
| azzuraphp | 0,64 | 0,85 | 0,82 |
| nginx + PHP-FPM | 0,81 | 1,06 | 1,08 |
| nginx + azzuraphp | 1,15 | 1,51 | 1,57 |
| Container | 1,11 | 1,34 | 1,35 |
| azzuraphp, database lewat TCP | 0,65 | 0,82 | 0,83 |
| azzuraphp 0.1.0 | 1,59 | 2,05 | 2,14 |

| Satu kasir, rata-rata (ms) | azzuraphp | nginx + PHP-FPM | nginx + azzuraphp | Container |
|---|---:|---:|---:|---:|
| PHP | 2,2 | 2,3 | 2,3 | 2,7 |
| Database | 20 | 20,1 | 20,9 | 23,2 |
| Server web dan jaringan | 3,5 | 4 | 4,3 | 4,5 |

| Semua putaran | Putaran | Permintaan | Gagal | Penjualan dijawab | Penjualan tercatat |
|---|---:|---:|---:|---:|---:|
| azzuraphp | 3 | 6.724 | 0 | 995 | 995 |
| nginx + PHP-FPM | 3 | 6.345 | 0 | 934 | 934 |
| nginx + azzuraphp | 3 | 6.400 | 0 | 944 | 944 |
| Container | 3 | 5.473 | 0 | 806 | 806 |
| azzuraphp, database lewat TCP | 2 | 4.108 | 0 | 606 | 606 |
| azzuraphp 0.1.0 | 2 | 3.889 | 0 | 572 | 572 |

</details>

## RAM, disk, dan waktu menyala

<p>
<img src="grafik/ram.svg" alt="RAM" width="410">
<img src="grafik/siap.svg" alt="Dari menyala sampai menjawab" width="410">
<img src="grafik/disk.svg" alt="Ruang di disk" width="410">
</p>

<details>
<summary>Tabel angka</summary>

| RAM (MB) | azzuraphp | nginx + PHP-FPM | nginx + azzuraphp | Container |
|---|---:|---:|---:|---:|
| Baru menyala | 14 | 15,9 | 18,2 | 23 |
| 10 kasir serentak | 24,8 | 25,8 | 30 | 30,2 |
| Semenit setelah sepi | 14,2 | 16,3 | 19,9 | 30 |

Isi cgroup-nya: anon, shmem, dan kernel. Simpanan berkas tidak dihitung, karena bisa dibuang kapan saja.

|  | azzuraphp | nginx + PHP-FPM | nginx + azzuraphp | Container |
|---|---:|---:|---:|---:|
| Dari menyala sampai menjawab (detik) | 0,72 | 0,7 | 0,74 | 2,84 |
| Ruang di disk (MB) | 126 | 124 | 127 | 133 |

</details>

## Tanpa database

<p>
<img src="grafik/halaman-median.svg" alt="Waktu jawab tanpa database, satu pengunjung" width="410">
<img src="grafik/halaman.svg" alt="Tanpa database, 8 serentak" width="410">
<img src="grafik/halaman-cpu.svg" alt="CPU tanpa database" width="410">
<img src="grafik/murni.svg" alt="PHP saja" width="410">
<img src="grafik/htaccess.svg" alt="CPU halaman PHP kosong menurut isi .htaccess" width="410">
</p>

<details>
<summary>Tabel angka</summary>

| Waktu jawab satu pengunjung, median (ms) | azzuraphp | nginx + PHP-FPM | nginx + azzuraphp | Container |
|---|---:|---:|---:|---:|
| Halaman PHP kosong | 1,98 | 2,19 | 2,59 | 2,69 |
| Berkas statis | 1,49 | 1,47 | 1,48 | 1,8 |

| Permintaan per detik, 8 serentak | azzuraphp | nginx + PHP-FPM | nginx + azzuraphp | Container |
|---|---:|---:|---:|---:|
| Halaman PHP kosong | 904 | 882 | 840 | 721 |
| Berkas statis | 806 | 821 | 813 | 683 |

| CPU (ms per permintaan), 8 serentak | azzuraphp | nginx + PHP-FPM | nginx + azzuraphp | Container |
|---|---:|---:|---:|---:|
| Halaman PHP kosong | 1,15 | 1,57 | 1,68 | 1,9 |
| Berkas statis | 0,51 | 0,43 | 0,43 | 0,47 |

| PHP saja (ms) | azzuraphp | Container |
|---|---:|---:|
| Hitungan | 127 | 133 |
| Array dan urut | 749 | 738 |
| Teks dan regex | 230 | 235 |
| JSON | 391 | 400 |
| Objek dan fungsi | 570 | 508 |
| Sidik SHA-256 | 551 | 578 |
| Kata sandi (bcrypt) | 159 | 185 |

| CPU halaman PHP kosong (ms per permintaan), 8 serentak | azzuraphp |
|---|---:|
| Tanpa .htaccess | 1,1 |
| Aturan aplikasi kasir | 1,19 |
| Aturan WP Rocket | 1,3 |

</details>
