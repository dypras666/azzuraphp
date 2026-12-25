// Membuat grafik di uji/grafik/ dan halaman uji/hasil.md dari angka di uji/angka/. Jalankan: node uji/grafik.mjs
import { mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';

const SINI = new URL('./', import.meta.url), FOLDER = new URL('grafik/', SINI), LEBAR = 410, TEPI = 16, KANAN = LEBAR - TEPI;
const baca = (nama) => JSON.parse(readFileSync(new URL(`angka/${nama}.json`, SINI), 'utf8'));
const { alat: ALAT, sisi: SISI, disk_mb: DISK, htaccess: HTACCESS } = baca('keterangan'), kasir = baca('kasir'), RAM = baca('ram'), halaman = baca('halaman'), cpu = baca('cpu');

// ---- angka ----

const tengah = (l) => { const u = l.filter((x) => x != null).sort((a, b) => a - b), n = u.length >> 1; return u.length ? (u.length % 2 ? u[n] : (u[n - 1] + u[n]) / 2) : null; };
const SERI = Object.keys(SISI).map((nama, i) => ({ nama, warna: 'w' + (i + 1) })); // warna menempel ke servernya
const milik = (l, s) => l.filter((x) => x.sisi === s.nama);
const TAHAP = kasir[0].tahap.map((t) => t.serentak);
const LAIN = [...new Set(kasir.map((p) => p.sisi))].filter((n) => !SISI[n]).map((nama) => ({ nama })); // hanya masuk tabel
/** Nilai tengah dari semua putaran, menurut jumlah kasir yang serentak. */
const menurut = (ambil, seri = SERI) => seri.map((s) => ({ ...s, nilai: TAHAP.map((_, i) => tengah(milik(kasir, s).map((p) => ambil(p.tahap[i])))) }));
/** Nilai tengah tiap server untuk satu ukuran. */
const tiap = (l, ambil) => SERI.map((s) => tengah(milik(l, s).map(ambil)));

// ---- gambar ----

rmSync(FOLDER, { recursive: true, force: true });
mkdirSync(FOLDER);
const GAYA = `<style>
text{font:13px system-ui,-apple-system,"Segoe UI",sans-serif;fill:#191919}
.judul{font-size:14px;font-weight:600}.angka{font-weight:600}.redup{fill:#666;font-size:12px}
.alas{fill:#fff;stroke:#e7e7e7}.kisi{stroke:#e7e7e7}.sumbu{stroke:#c2c2c2}.tunjuk{stroke:#949494;fill:none}
.w1{fill:#257de0}.w2{fill:#f47230}.g{stroke-width:2;fill:none;stroke-linejoin:round;stroke-linecap:round}.g1{stroke:#257de0}.g2{stroke:#f47230}.titik{stroke:#fff;stroke-width:2}
@media(prefers-color-scheme:dark){text{fill:#efefef}.redup{fill:#9c9c9c}.alas{fill:#0d1117;stroke:#303030}.kisi{stroke:#303030}.sumbu{stroke:#474747}.tunjuk{stroke:#757575}
.w1{fill:#338ced}.w2{fill:#e76624}.g1{stroke:#338ced}.g2{stroke:#e76624}.titik{stroke:#0d1117}}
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
const legenda = () => { let x = TEPI; return SERI.map((s) => { const isi = `<circle class="${s.warna}" cx="${b(x + 5)}" cy="46" r="5"/>` + teks(x + 16, 50, s.nama, 'redup'); x += 34 + s.nama.length * 6.3; return isi; }).join(''); };
const tik = (maks) => { const kasar = maks / 4, p = 10 ** Math.floor(Math.log10(kasar)), l = [1, 2, 2.5, 5, 10].map((x) => x * p).find((x) => x >= kasar); return Array.from({ length: Math.ceil(maks / l) + 1 }, (_, i) => i * l); };

/** Garis menurut jumlah kasir yang serentak, dengan angka di ujung kanannya. */
function garis(file, judul, satuan, seri) {
  const t = tik(Math.max(...seri.flatMap((s) => s.nilai))), x0 = 52, x1 = KANAN - 54, y1 = 74, y0 = 214, akhir = TAHAP.length - 1;
  const X = (i) => b(x0 + 10 + i * (x1 - x0 - 10) / akhir), Y = (v) => b(y0 - v / t.at(-1) * (y0 - y1));
  let isi = legenda() + t.map((v) => teks(x0 - 8, Y(v) + 4, angka(v), 'redup', 'end') + `<path class="${v ? 'kisi' : 'sumbu'}" d="M${x0} ${Math.round(Y(v)) + .5}H${x1}"/>`).join('') + TAHAP.map((n, i) => teks(X(i), y0 + 18, n, 'redup', 'middle')).join('') + teks((x0 + x1) / 2, y0 + 36, 'kasir serentak', 'redup', 'middle');
  for (const [k, s] of seri.entries()) isi += `<path class="g g${k + 1}" d="M${s.nilai.map((v, i) => `${X(i)} ${Y(v)}`).join('L')}"/>` + s.nilai.map((v, i) => `<circle class="${s.warna} titik" cx="${X(i)}" cy="${Y(v)}" r="5">${petunjuk(`${s.nama}, ${TAHAP[i]} kasir: ${angka(v)} ${satuan}`)}</circle>`).join('');
  let batas = Infinity; // angka yang berdempetan digeser dan diberi garis penunjuk
  for (const u of seri.map((s) => ({ v: s.nilai[akhir], y: Y(s.nilai[akhir]), warna: s.warna })).sort((p, q) => q.y - p.y)) { const y = Math.min(u.y, batas - 15); batas = y; isi += (Math.abs(y - u.y) > 2 ? `<path class="tunjuk" d="M${X(akhir) + 7} ${u.y}L${x1 + 12} ${b(y)}"/>` : '') + `<circle class="${u.warna}" cx="${x1 + 17}" cy="${b(y)}" r="3.5"/>` + teks(x1 + 24, y + 4.5, angka(u.v), 'angka'); }
  kartu(file, judul, satuan, y0 + 50, isi);
}
/** Batang berkelompok: satu kelompok untuk tiap baris, satu warna untuk tiap server. */
function kelompok(file, judul, satuan, baris) {
  const maks = Math.max(...baris.flatMap((x) => x[1])), lebar = KANAN - 48 - TEPI; let y = 64, isi = legenda();
  for (const [ket, l] of baris) {
    isi += teks(TEPI, y + 12, ket); y += 19;
    for (const [i, v] of l.entries()) { const w = v / maks * lebar; isi += batang(TEPI, y, w, 10, SERI[i].warna, `${ket}, ${SERI[i].nama}: ${angka(v)} ${satuan}`) + teks(TEPI + Math.max(w, 1.5) + 7, y + 9.5, angka(v), 'angka'); y += 14; }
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
const berdua = (l) => SERI.map((s, i) => [s.nama, l[i], s.warna]);

// ---- isi ----

const UKURAN = [
  ['laju', 'Permintaan yang dilayani', 'per detik', (t) => t.per_detik],
  ['struk', 'Penjualan yang tersimpan', 'struk per menit', (t) => t.struk_per_menit],
  ['median', 'Waktu jawab, median', 'ms', (t) => t.p50],
  ['p95', 'Waktu jawab, 95% tercepat', 'ms', (t) => t.p95],
  ['cpu', 'CPU server web dan PHP', 'ms per permintaan', (t) => t.cpu_ms],
];
for (const [file, judul, satuan, ambil] of UKURAN) garis(file, judul, satuan, menurut(ambil));
const bagi = [['PHP', (t) => t.server - t.db], ['Database', (t) => t.db], ['Server web dan jaringan', (t) => t.rata - t.server]].map(([ket, f]) => [ket, tiap(kasir, (p) => f(p.tahap[0]))]);
kelompok('bagi', 'Waktunya habis di mana, satu kasir', 'ms', bagi);

const ram = [['Baru menyala', tiap(RAM, (x) => x.awal_mb)], ['50 kasir serentak', tiap(RAM, (x) => x.ramai_mb)], ['Semenit setelah sepi', tiap(RAM, (x) => x.sepi_mb)]];
kelompok('ram', 'RAM', 'MB', ram);
const siap = tiap(kasir, (p) => p.siap_ms / 1000), disk = SERI.map((s) => DISK[s.nama]);
deretan('siap', 'Dari menyala sampai menjawab', 'detik', berdua(siap));
deretan('disk', 'Ruang di disk', 'MB', berdua(disk));

const JALUR = { '/uji-kosong.php': 'Halaman PHP kosong', '/aset/inti.js': 'Berkas statis' };
const lajuHalaman = Object.entries(JALUR).map(([j, ket]) => [ket, tiap(halaman, (x) => x.halaman[j].per_detik)]), cpuHalaman = Object.entries(JALUR).map(([j, ket]) => [ket, tiap(halaman, (x) => x.halaman[j].cpu_ms)]);
kelompok('halaman', 'Tanpa database, 10 serentak', 'per detik', lajuHalaman);
kelompok('halaman-cpu', 'CPU tanpa database', 'ms per permintaan', cpuHalaman);
const murni = Object.keys(cpu[0].ms).map((k) => [k, tiap(cpu, (x) => x.ms[k])]);
kelompok('murni', 'PHP saja', 'ms', murni);
deretan('htaccess', 'Halaman PHP kosong menurut isi .htaccess', 'per detik', HTACCESS);

// ---- halaman ----

const nama = SERI.map((s) => s.nama), semua = kasir.flatMap((p) => p.tahap), bulat = (n) => new Intl.NumberFormat('id-ID').format(n);
const gambar = (...l) => `<p>\n${l.map((f) => `<img src="grafik/${f}.svg" alt="${daftar[f]}" width="${LEBAR}">`).join('\n')}\n</p>\n`;
const tabel = (kepala, baris) => `| ${kepala.join(' | ')} |\n|${kepala.map((_, i) => (i ? '---:' : '---')).join('|')}|\n${baris.map((x) => `| ${x.map((v) => (typeof v === 'number' || v === null ? angka(v) : v)).join(' | ')} |`).join('\n')}\n`;
const lipat = (...isi) => `<details>\n<summary>Tabel angka</summary>\n\n${isi.join('\n')}\n</details>\n`;
const perTahap = ([, judul, satuan, ambil]) => tabel([`${judul} (${satuan}), menurut kasir serentak`, ...TAHAP.map(String)], menurut(ambil, [...SERI, ...LAIN]).map((s) => [s.nama, ...s.nilai]));
writeFileSync(new URL('hasil.md', SINI), `# Hasil ukur

${ALAT}. Tiap angka adalah nilai tengah dari beberapa putaran yang dijalankan selang-seling.

${tabel(['', ...nama], Object.keys(SISI[nama[0]]).map((k) => [k, ...nama.map((n) => SISI[n][k])])).replaceAll('---:', '---')}
## Aplikasi kasir dengan MariaDB

${gambar('laju', 'struk', 'median', 'p95', 'cpu', 'bagi')}
${lipat(...UKURAN.map(perTahap), tabel(['Satu kasir, rata-rata (ms)', ...nama], bagi.map(([k, l]) => [k, ...l])), tabel(['Semua putaran', ...nama], [
  ['Putaran', ...SERI.map((s) => milik(kasir, s).length)], ['Permintaan', ...SERI.map((s) => bulat(milik(kasir, s).flatMap((p) => p.tahap).reduce((n, t) => n + t.n + t.gagal, 0)))], ['Gagal', ...SERI.map((s) => milik(kasir, s).flatMap((p) => p.tahap).reduce((n, t) => n + t.gagal, 0))],
  ['Penjualan dijawab', ...SERI.map((s) => bulat(milik(kasir, s).reduce((n, p) => n + p.jual.dijawab, 0)))], ['Penjualan tercatat', ...SERI.map((s) => bulat(milik(kasir, s).reduce((n, p) => n + p.jual.tercatat, 0)))]]))}
## RAM, disk, dan waktu menyala

${gambar('ram', 'siap', 'disk')}
${lipat(tabel(['RAM (MB)', ...nama], ram.map(([k, l]) => [k, ...l])) + '\nIsi cgroup-nya: anon, shmem, dan kernel. Simpanan berkas tidak dihitung, karena bisa dibuang kapan saja.\n', tabel(['', ...nama], [['Dari menyala sampai menjawab (detik)', ...siap], ['Ruang di disk (MB)', ...disk]]))}
## Tanpa database

${gambar('halaman', 'halaman-cpu', 'murni', 'htaccess')}
${lipat(tabel(['Permintaan per detik, 10 serentak', ...nama], lajuHalaman.map(([k, l]) => [k, ...l])), tabel(['CPU, ms per permintaan', ...nama], cpuHalaman.map(([k, l]) => [k, ...l])), tabel(['PHP saja (ms)', ...nama], murni.map(([k, l]) => [k, ...l])), tabel(['Halaman PHP kosong per detik, 10 serentak', 'azzuraphp'], HTACCESS))}
`.replace(/\n{3,}/g, '\n\n').trimEnd() + '\n');
console.log(`${Object.keys(daftar).length} grafik dan hasil.md dibuat dari ${kasir.length} putaran, ${bulat(semua.reduce((n, t) => n + t.n, 0))} permintaan`);
