// Membuat grafik di uji/grafik/ dan halaman uji/hasil.md dari angka di uji/angka/. Jalankan: node uji/grafik.mjs
import { mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';

const SINI = new URL('./', import.meta.url), FOLDER = new URL('grafik/', SINI), LEBAR = 410, TEPI = 16, KANAN = LEBAR - TEPI;
const baca = (nama) => JSON.parse(readFileSync(new URL(`angka/${nama}.json`, SINI), 'utf8'));
const { alat: ALAT, versi: VERSI, catatan: CATATAN, sisi: SISI, disk_mb: DISK, htaccess: HTACCESS } = baca('keterangan'), kasir = baca('kasir'), RAM = baca('ram'), halaman = baca('halaman'), cpu = baca('cpu');

// ---- angka ----

const tengah = (l) => { const u = l.filter((x) => x != null).sort((a, b) => a - b), n = u.length >> 1; return u.length ? (u.length % 2 ? u[n] : (u[n - 1] + u[n]) / 2) : null; };
const SERI = Object.keys(SISI).map((nama, i) => ({ nama, warna: 'w' + (i + 1) })); // warna menempel ke servernya
const milik = (l, s) => l.filter((x) => x.sisi === s.nama);
const TAHAP = kasir[0].tahap.map((t) => t.serentak);
const LAIN = [...new Set(kasir.map((p) => p.sisi))].filter((n) => !SISI[n]).map((nama) => ({ nama })); // hanya masuk tabel
const seri = (...nama) => SERI.filter((s) => nama.includes(s.nama));
/** Nilai tengah dari semua putaran, menurut jumlah kasir yang serentak. */
const menurut = (ambil, l = SERI) => l.map((s) => ({ ...s, nilai: TAHAP.map((_, i) => tengah(milik(kasir, s).map((p) => ambil(p.tahap[i])))) }));
/** Nilai tengah tiap server untuk satu ukuran. */
const tiap = (l, ambil, s = SERI) => s.map((x) => tengah(milik(l, x).map(ambil)));

// ---- gambar ----

rmSync(FOLDER, { recursive: true, force: true });
mkdirSync(FOLDER);
const GAYA = `<style>
text{font:13px system-ui,-apple-system,"Segoe UI",sans-serif;fill:#191919}
.judul{font-size:14px;font-weight:600}.angka{font-weight:600}.redup{fill:#666;font-size:12px}
.alas{fill:#fff;stroke:#e7e7e7}
.w1{fill:#257de0}.w2{fill:#f47230}.w3{fill:#00b894}.w4{fill:#f2a600}
@media(prefers-color-scheme:dark){text{fill:#efefef}.redup{fill:#9c9c9c}.alas{fill:#0d1117;stroke:#303030}
.w1{fill:#338ced}.w2{fill:#e76624}.w3{fill:#00a888}.w4{fill:#d28e05}}
</style>`;
const angka = (n) => n === null ? '–' : new Intl.NumberFormat('id-ID', { maximumFractionDigits: Math.abs(n) >= 100 ? 0 : Math.abs(n) >= 10 ? 1 : 2 }).format(n), b = (n) => Math.round(n * 10) / 10;
const teks = (x, y, isi, kelas = '', rata = '') => `<text x="${b(x)}" y="${b(y)}"${kelas && ` class="${kelas}"`}${rata && ` text-anchor="${rata}"`}>${isi}</text>`;
const petunjuk = (isi) => `<title>${isi}</title>`;
const daftar = {};
const kartu = (file, judul, satuan, tinggi, isi) => {
  daftar[file] = judul;
  writeFileSync(new URL(file + '.svg', FOLDER), `<svg xmlns="http://www.w3.org/2000/svg" width="${LEBAR}" height="${b(tinggi)}" viewBox="0 0 ${LEBAR} ${b(tinggi)}" role="img">
<title>${judul}</title>${GAYA}
<rect class="alas" x=".5" y=".5" width="${LEBAR - 1}" height="${b(tinggi - 1)}" rx="8"/>
${teks(TEPI, 28, judul, 'judul')}${teks(KANAN, 28, satuan, 'redup', 'end')}
${isi}
</svg>
`);
};
/** Batang mendatar: siku di garis nol, ujungnya membulat. */
const batang = (x, y, w, h, kelas, ket) => { w = Math.max(w, 1.5); const r = Math.min(4, w / 2, h / 2); return `<path class="${kelas}" d="M${x} ${b(y)}h${b(w - r)}a${b(r)} ${b(r)} 0 0 1 ${b(r)} ${b(r)}v${b(h - 2 * r)}a${b(r)} ${b(r)} 0 0 1 ${b(-r)} ${b(r)}h${b(r - w)}z">${petunjuk(ket)}</path>`; };
/** Nama tiap warna, sebaris kalau muat. Kalau tidak, dibagi dua kolom. */
function legenda(l) {
  const lebar = l.map((s) => 34 + s.nama.length * 6.3), sebaris = lebar.reduce((a, c) => a + c, 0) <= KANAN - TEPI + 18; let x = TEPI, isi = '';
  for (const [i, s] of l.entries()) {
    const y = sebaris ? 46 : 46 + 19 * (i >> 1); if (!sebaris) x = TEPI + (i % 2) * 160;
    isi += `<circle class="${s.warna}" cx="${b(x + 5)}" cy="${y}" r="5"/>` + teks(x + 16, y + 4, s.nama, 'redup'); x += lebar[i];
  }
  return [isi, sebaris ? 64 : 64 + 19 * ((l.length - 1) >> 1)];
}

/** Batang berkelompok: satu kelompok untuk tiap baris, satu warna untuk tiap server. */
function kelompok(file, judul, satuan, baris, l = SERI) {
  const maks = Math.max(...baris.flatMap((x) => x[1])), lebar = KANAN - 48 - TEPI; let [isi, y] = legenda(l);
  for (const [ket, nilai] of baris) {
    isi += teks(TEPI, y + 12, ket); y += 19;
    for (const [i, v] of nilai.entries()) { const w = v / maks * lebar; isi += batang(TEPI, y, w, 10, l[i].warna, `${ket}, ${l[i].nama}: ${angka(v)} ${satuan}`) + teks(TEPI + Math.max(w, 1.5) + 7, y + 9.5, angka(v), 'angka'); y += 14; }
    y += 9;
  }
  kartu(file, judul, satuan, y + 6, isi);
}
/** Satu ukuran untuk beberapa baris. Warnanya boleh berbeda tiap baris. */
function deretan(file, judul, satuan, baris) {
  const maks = Math.max(...baris.map((x) => x[1])), lebar = KANAN - 48 - TEPI; let y = 42, isi = '';
  for (const [ket, v, warna = 'w1'] of baris) { const w = v / maks * lebar; isi += teks(TEPI, y + 12, ket) + batang(TEPI, y + 19, w, 10, warna, `${ket}: ${angka(v)} ${satuan}`) + teks(TEPI + Math.max(w, 1.5) + 7, y + 28.5, angka(v), 'angka'); y += 42; }
  kartu(file, judul, satuan, y + 2, isi);
}
const berjajar = (l, s = SERI) => s.map((x, i) => [x.nama, l[i], x.warna]);

// ---- isi ----

const [UTAMA, NGINX, DEPAN, WADAH] = SERI.map((s) => s.nama);
const UKURAN = [
  ['laju', 'Permintaan yang dilayani', 'per detik', (t) => t.per_detik],
  ['struk', 'Penjualan yang tersimpan', 'struk per menit', (t) => t.struk_per_menit],
  ['median', 'Waktu jawab, median', 'ms', (t) => t.p50],
  ['p95', 'Waktu jawab, 95% tercepat', 'ms', (t) => t.p95],
  ['cpu', 'CPU server web dan PHP', 'ms per permintaan', (t) => t.cpu_ms],
  ['cpu-web', 'CPU server webnya saja', 'ms per permintaan', (t) => t.web_ms],
];
for (const [file, judul, satuan, ambil] of UKURAN) { const l = menurut(ambil); kelompok(file, judul, satuan, TAHAP.map((n, i) => [`${n} kasir serentak`, l.map((s) => s.nilai[i])])); }
const bagi = [['PHP', (t) => t.server - t.db], ['Database', (t) => t.db], ['Server web dan jaringan', (t) => t.rata - t.server]].map(([ket, f]) => [ket, tiap(kasir, (p) => f(p.tahap[0]))]);
kelompok('bagi', 'Waktunya habis di mana, satu kasir', 'ms', bagi);
const sepuluh = TAHAP.indexOf(10), tcp = LAIN.find((s) => s.nama === 'azzuraphp, database lewat TCP'), lama = LAIN.filter((s) => s !== tcp);
deretan('versi', 'CPU server webnya, 10 kasir serentak', 'ms per permintaan', [SERI[0], ...lama, ...SERI.slice(1)].map((s) => [s.nama === UTAMA ? VERSI : s.nama, menurut((t) => t.web_ms, [s])[0].nilai[sepuluh], s.warna ?? 'w1']));
deretan('jalur-db', 'CPU menurut jalur database, 10 kasir', 'ms per permintaan', [['Soket Unix', SERI[0]], ['TCP', tcp]].map(([ket, s]) => [ket, menurut((t) => t.cpu_ms, [s])[0].nilai[sepuluh]]));

const ram = [['Baru menyala', tiap(kasir, (p) => p.ram_awal_mb)], ['10 kasir serentak', tiap(kasir, (p) => p.tahap[sepuluh].ram_mb)], ['Semenit setelah sepi', tiap(RAM, (x) => x.sepi_mb)]];
kelompok('ram', 'RAM', 'MB', ram);
const siap = tiap(kasir, (p) => p.siap_ms / 1000), berdisk = seri(...Object.keys(DISK)), disk = berdisk.map((s) => DISK[s.nama]);
deretan('siap', 'Dari menyala sampai menjawab', 'detik', berjajar(siap));
deretan('disk', 'Ruang di disk', 'MB', berjajar(disk, berdisk));

const JALUR = { '/uji-kosong.php': 'Halaman PHP kosong', '/aset/inti.js': 'Berkas statis' };
const menurutHalaman = (serentak, ukuran) => Object.entries(JALUR).map(([j, ket]) => [ket, tiap(halaman, (x) => x.halaman[`${j} ${serentak}`][ukuran])]);
const jedaHalaman = menurutHalaman(1, 'p50'), lajuHalaman = menurutHalaman(8, 'per_detik'), cpuHalaman = menurutHalaman(8, 'cpu_ms');
kelompok('halaman-median', 'Waktu jawab tanpa database, satu pengunjung', 'ms', jedaHalaman);
kelompok('halaman', 'Tanpa database, 8 serentak', 'per detik', lajuHalaman);
kelompok('halaman-cpu', 'CPU tanpa database', 'ms per permintaan', cpuHalaman);
const berPHP = seri(...new Set(cpu.map((x) => x.sisi))), murni = Object.keys(cpu[0].ms).map((k) => [k, tiap(cpu, (x) => x.ms[k], berPHP)]);
kelompok('murni', 'PHP saja', 'ms', murni, berPHP);
deretan('htaccess', 'CPU halaman PHP kosong menurut isi .htaccess', 'ms', HTACCESS);

// ---- halaman ----

const nama = SERI.map((s) => s.nama), semua = kasir.flatMap((p) => p.tahap), bulat = (n) => new Intl.NumberFormat('id-ID').format(n);
const gambar = (...l) => `<p>\n${l.map((f) => `<img src="grafik/${f}.svg" alt="${daftar[f]}" width="${LEBAR}">`).join('\n')}\n</p>\n`;
const tabel = (kepala, baris) => `| ${kepala.join(' | ')} |\n|${kepala.map((_, i) => (i ? '---:' : '---')).join('|')}|\n${baris.map((x) => `| ${x.map((v) => (typeof v === 'number' || v === null ? angka(v) : v)).join(' | ')} |`).join('\n')}\n`;
const lipat = (...isi) => `<details>\n<summary>Tabel angka</summary>\n\n${isi.join('\n')}\n</details>\n`;
const perTahap = ([, judul, satuan, ambil]) => tabel([`${judul} (${satuan}), menurut kasir serentak`, ...TAHAP.map(String)], menurut(ambil, [...SERI, ...LAIN]).map((s) => [s.nama, ...s.nilai]));
const jumlah = (s, f) => milik(kasir, s).reduce((n, p) => n + f(p), 0), pertahap = (f) => (p) => p.tahap.reduce((n, t) => n + f(t), 0);
writeFileSync(new URL('hasil.md', SINI), `# Hasil ukur

${ALAT}. Tiap angka adalah nilai tengah dari beberapa putaran yang dijalankan selang-seling. ${CATATAN}

${tabel(['', ...nama], Object.keys(SISI[UTAMA]).map((k) => [k, ...nama.map((n) => SISI[n][k])])).replaceAll('---:', '---')}
## Aplikasi kasir dengan MariaDB

${gambar('laju', 'struk', 'median', 'p95', 'cpu', 'cpu-web', 'versi', 'jalur-db', 'bagi')}
${lipat(...UKURAN.map(perTahap), tabel(['Satu kasir, rata-rata (ms)', ...nama], bagi.map(([k, l]) => [k, ...l])), tabel(['Semua putaran', 'Putaran', 'Permintaan', 'Gagal', 'Penjualan dijawab', 'Penjualan tercatat'], [...SERI, ...LAIN].map((s) => [s.nama, milik(kasir, s).length, bulat(jumlah(s, pertahap((t) => t.n + t.gagal))), jumlah(s, pertahap((t) => t.gagal)), bulat(jumlah(s, (p) => p.jual.dijawab)), bulat(jumlah(s, (p) => p.jual.tercatat))])))}
## RAM, disk, dan waktu menyala

${gambar('ram', 'siap', 'disk')}
${lipat(tabel(['RAM (MB)', ...nama], ram.map(([k, l]) => [k, ...l])) + '\nIsi cgroup-nya: anon, shmem, dan kernel. Simpanan berkas tidak dihitung, karena bisa dibuang kapan saja.\n', tabel(['', ...nama], [['Dari menyala sampai menjawab (detik)', ...siap], ['Ruang di disk (MB)', ...nama.map((n) => DISK[n] ?? null)]]))}
## Tanpa database

${gambar('halaman-median', 'halaman', 'halaman-cpu', 'murni', 'htaccess')}
${lipat(tabel(['Waktu jawab satu pengunjung, median (ms)', ...nama], jedaHalaman.map(([k, l]) => [k, ...l])), tabel(['Permintaan per detik, 8 serentak', ...nama], lajuHalaman.map(([k, l]) => [k, ...l])), tabel(['CPU (ms per permintaan), 8 serentak', ...nama], cpuHalaman.map(([k, l]) => [k, ...l])), tabel(['PHP saja (ms)', ...berPHP.map((s) => s.nama)], murni.map(([k, l]) => [k, ...l])), tabel(['CPU halaman PHP kosong (ms per permintaan), 8 serentak', UTAMA], HTACCESS))}
`.replace(/\n{3,}/g, '\n\n').trimEnd() + '\n');
console.log(`${Object.keys(daftar).length} grafik dan hasil.md dibuat dari ${kasir.length} putaran, ${bulat(semua.reduce((n, t) => n + t.n, 0))} permintaan`);
