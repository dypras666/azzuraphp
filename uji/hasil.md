# Hasil ukur

Aplikasi kasir PHP dengan MariaDB di STB HG680P: Amlogic S905X, 4 inti Cortex-A53, RAM 2 GB, Debian 13. Tiap angka adalah nilai tengah dari beberapa putaran yang dijalankan selang-seling.

|  | azzuraphp | Container nginx dan PHP-FPM |
|---|---|---|
| Server web | azzuraphp 0.1.0 | nginx |
| PHP | 8.3.38, PHP-FPM | 8.3.38, PHP-FPM, image `serversideup/php:8.3-fpm-nginx-alpine` di Podman |
| Pekerja | paling banyak 6, dinyalakan saat dibutuhkan | 6, selalu menyala |
| OPcache | 128 MB | 256 MB |
| Database | MariaDB 11.8 di STB yang sama, sambungan tetap | MariaDB 11.8 di STB yang sama, sambungan tetap |
| Batas RAM | 512 MB | 512 MB |
| CPUWeight | 10 | 10 |

## Aplikasi kasir dengan MariaDB

<p>
<img src="grafik/laju.svg" alt="Permintaan yang dilayani" width="410">
<img src="grafik/struk.svg" alt="Penjualan yang tersimpan" width="410">
<img src="grafik/median.svg" alt="Waktu jawab, median" width="410">
<img src="grafik/p95.svg" alt="Waktu jawab, 95% tercepat" width="410">
<img src="grafik/cpu.svg" alt="CPU server web dan PHP" width="410">
<img src="grafik/bagi.svg" alt="Waktunya habis di mana, satu kasir" width="410">
</p>

<details>
<summary>Tabel angka</summary>

| Permintaan yang dilayani (per detik), menurut kasir serentak | 1 | 5 | 10 | 25 | 50 |
|---|---:|---:|---:|---:|---:|
| azzuraphp | 33,1 | 95,3 | 92,4 | 96 | 91,9 |
| Container nginx dan PHP-FPM | 31,7 | 89,1 | 100 | 98,6 | 90,3 |

| Penjualan yang tersimpan (struk per menit), menurut kasir serentak | 1 | 5 | 10 | 25 | 50 |
|---|---:|---:|---:|---:|---:|
| azzuraphp | 333 | 794 | 787 | 902 | 832 |
| Container nginx dan PHP-FPM | 320 | 751 | 855 | 926 | 815 |

| Waktu jawab, median (ms), menurut kasir serentak | 1 | 5 | 10 | 25 | 50 |
|---|---:|---:|---:|---:|---:|
| azzuraphp | 19 | 36,8 | 86,1 | 242 | 515 |
| Container nginx dan PHP-FPM | 19 | 37,4 | 80,5 | 237 | 520 |

| Waktu jawab, 95% tercepat (ms), menurut kasir serentak | 1 | 5 | 10 | 25 | 50 |
|---|---:|---:|---:|---:|---:|
| azzuraphp | 71,9 | 130 | 221 | 400 | 693 |
| Container nginx dan PHP-FPM | 77,4 | 140 | 209 | 380 | 709 |

| CPU server web dan PHP (ms per permintaan), menurut kasir serentak | 1 | 5 | 10 | 25 | 50 |
|---|---:|---:|---:|---:|---:|
| azzuraphp | 8,01 | 8,45 | 8,89 | 9,11 | 9,17 |
| Container nginx dan PHP-FPM | 7,06 | 7,38 | 7,5 | 7,69 | 7,7 |

| Satu kasir, rata-rata (ms) | azzuraphp | Container nginx dan PHP-FPM |
|---|---:|---:|
| PHP | 2,7 | 2,7 |
| Database | 23,2 | 23,8 |
| Server web dan jaringan | 4,25 | 4,35 |

| Semua putaran | azzuraphp | Container nginx dan PHP-FPM |
|---|---:|---:|
| Putaran | 6 | 6 |
| Permintaan | 20.072 | 20.280 |
| Gagal | 0 | 0 |
| Penjualan dijawab | 2.994 | 3.024 |
| Penjualan tercatat | 2.994 | 3.024 |

</details>

## RAM, disk, dan waktu menyala

<p>
<img src="grafik/ram.svg" alt="RAM" width="410">
<img src="grafik/siap.svg" alt="Dari menyala sampai menjawab" width="410">
<img src="grafik/disk.svg" alt="Ruang di disk" width="410">
</p>

<details>
<summary>Tabel angka</summary>

| RAM (MB) | azzuraphp | Container nginx dan PHP-FPM |
|---|---:|---:|
| Baru menyala | 14,1 | 23 |
| 50 kasir serentak | 27,3 | 31,1 |
| Semenit setelah sepi | 17,7 | 29,8 |

Isi cgroup-nya: anon, shmem, dan kernel. Simpanan berkas tidak dihitung, karena bisa dibuang kapan saja.

|  | azzuraphp | Container nginx dan PHP-FPM |
|---|---:|---:|
| Dari menyala sampai menjawab (detik) | 0,72 | 2,37 |
| Ruang di disk (MB) | 128 | 133 |

</details>

## Tanpa database

<p>
<img src="grafik/halaman.svg" alt="Tanpa database, 10 serentak" width="410">
<img src="grafik/halaman-cpu.svg" alt="CPU tanpa database" width="410">
<img src="grafik/murni.svg" alt="PHP saja" width="410">
<img src="grafik/htaccess.svg" alt="Halaman PHP kosong menurut isi .htaccess" width="410">
</p>

<details>
<summary>Tabel angka</summary>

| Permintaan per detik, 10 serentak | azzuraphp | Container nginx dan PHP-FPM |
|---|---:|---:|
| Halaman PHP kosong | 703 | 717 |
| Berkas statis | 715 | 731 |

| CPU, ms per permintaan | azzuraphp | Container nginx dan PHP-FPM |
|---|---:|---:|
| Halaman PHP kosong | 2,14 | 1,96 |
| Berkas statis | 1,09 | 0,48 |

| PHP saja (ms) | azzuraphp | Container nginx dan PHP-FPM |
|---|---:|---:|
| Hitungan | 127 | 133 |
| Array dan urut | 749 | 738 |
| Teks dan regex | 230 | 235 |
| JSON | 391 | 400 |
| Objek dan fungsi | 570 | 508 |
| Sidik SHA-256 | 551 | 578 |
| Kata sandi (bcrypt) | 159 | 185 |

| Halaman PHP kosong per detik, 10 serentak | azzuraphp |
|---|---:|
| Tanpa .htaccess | 704 |
| Aturan aplikasi kasir | 758 |
| Aturan WP Rocket | 693 |

</details>
