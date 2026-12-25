package main

import (
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// kepala adalah baris kepala HTTP menurut urutannya. Huruf besar dan kecil di namanya dianggap sama.
type kepala []barisKepala

type barisKepala struct{ nama, nilai string }

func samaNama(a, b string) bool { return len(a) == len(b) && strings.EqualFold(a, b) }

// ambil memberi isi yang pertama. Kosong: tidak ada.
func (h kepala) ambil(nama string) string {
	for i := range h {
		if samaNama(h[i].nama, nama) {
			return h[i].nilai
		}
	}
	return ""
}

func (h kepala) semua(nama string) (l []string) {
	for i := range h {
		if samaNama(h[i].nama, nama) {
			l = append(l, h[i].nilai)
		}
	}
	return l
}

func (h *kepala) tambah(nama, nilai string) { *h = append(*h, barisKepala{nama, nilai}) }

func (h *kepala) buang(nama string) {
	baru := (*h)[:0]
	for _, x := range *h {
		if !samaNama(x.nama, nama) {
			baru = append(baru, x)
		}
	}
	*h = baru
}

// pasang mengganti semua isi yang lama.
func (h *kepala) pasang(nama string, nilai ...string) {
	h.buang(nama)
	for _, x := range nilai {
		h.tambah(nama, x)
	}
}

// ---- membaca permintaan ----

// permintaan adalah satu permintaan dari pengunjung.
type permintaan struct {
	metode, alamat, protokol string // baris pertamanya, apa adanya
	uri                      string // alamatnya tanpa nama situs
	jalur, args              string // uri sebelum tanda tanya, dengan %XX yang sudah diuraikan, dan sesudahnya apa adanya
	host                     string
	kepala                   kepala
	panjang                  int64 // besar kirimannya. -1: dikirim berpotongan
	izin                     bool  // pengunjung menunggu izin sebelum mengirim isinya
	tutup                    bool  // sambungannya tidak dipakai lagi sesudah ini
	ip, port, sini, portSini string
	k                        *sambungan
}

const (
	maksKepala = 32 << 10 // sama seperti bawaan nginx
	maksBaris  = 200
)

// huruf yang boleh dipakai di nama kepala dan metode.
var hurufNama = func() (t [256]bool) {
	for c := range t {
		t[c] = hurufAngka(byte(c)) || strings.IndexByte("!#$%&'*+-.^_`|~", byte(c)) >= 0
	}
	return t
}()

func namaSah(s string) bool {
	for i := range len(s) {
		if !hurufNama[s[i]] {
			return false
		}
	}
	return s != ""
}

// bersih: tanpa huruf kendali, selain tab.
func bersih(s string) bool {
	for i := range len(s) {
		if c := s[i]; c < ' ' && c != '\t' || c == 0x7f {
			return false
		}
	}
	return true
}

// hostSah menerima nama atau alamat IP, dengan atau tanpa port. Boleh kosong.
func hostSah(s string) bool {
	if isi, ada := strings.CutPrefix(s, "["); ada {
		ip, sisa, _ := strings.Cut(isi, "]")
		if x, err := netip.ParseAddr(ip); err != nil || !x.Is6() || x.Zone() != "" || sisa != "" && sisa[0] != ':' {
			return false
		}
		s = sisa
	}
	nama, port, _ := strings.Cut(s, ":")
	for i := range len(nama) {
		if c := nama[i]; !hurufAngka(c) && strings.IndexByte("-._~", c) < 0 {
			return false
		}
	}
	return strings.Trim(port, "0123456789") == ""
}

// urai membaca kepala permintaan, yang tiap barisnya berakhir dengan CRLF. Selain 0, hasilnya status galat. Yang meragukan ditolak:
// kalau proxy di depan membacanya dengan cara lain, permintaan kedua bisa disembunyikan di dalam yang pertama.
func (r *permintaan) urai(teks string) int {
	baris, sisa, _ := strings.Cut(teks, "\r\n")
	metode, lain, _ := strings.Cut(baris, " ")
	alamat, protokol, _ := strings.Cut(lain, " ")
	*r = permintaan{metode: metode, alamat: alamat, protokol: protokol, kepala: r.kepala[:0], ip: r.ip, port: r.port, sini: r.sini, portSini: r.portSini, k: r.k}
	lama := protokol == "HTTP/1.0"
	switch {
	case !namaSah(metode) || alamat == "" || !bersih(alamat) || strings.IndexByte(alamat, '\t') >= 0 || !strings.HasPrefix(protokol, "HTTP/"):
		return 400
	case protokol != "HTTP/1.1" && !lama:
		return 505
	}
	if !r.uraiAlamat() {
		return 400
	}
	adaHost, adaPanjang, berpotong, terus := false, false, "", false
	for sisa != "" {
		baris, sisa, _ = strings.Cut(sisa, "\r\n")
		i := strings.IndexByte(baris, ':')
		if i < 0 || !namaSah(baris[:i]) || !bersih(baris[i+1:]) {
			return 400
		}
		nama, nilai := baris[:i], strings.Trim(baris[i+1:], " \t")
		switch len(nama) {
		case len("Host"):
			if strings.EqualFold(nama, "Host") {
				if adaHost || !hostSah(nilai) {
					return 400
				}
				if adaHost = true; r.host == "" { // nama situs di alamat lengkap didahulukan
					r.host = nilai
				}
				continue
			}
		case len("Expect"):
			if strings.EqualFold(nama, "Expect") {
				if !strings.EqualFold(nilai, "100-continue") {
					return 417
				}
				r.izin = !lama
			}
		case len("Connection"):
			if strings.EqualFold(nama, "Connection") {
				for x := range strings.SplitSeq(nilai, ",") {
					x = strings.TrimSpace(x)
					r.tutup = r.tutup || strings.EqualFold(x, "close")
					terus = terus || strings.EqualFold(x, "keep-alive")
				}
			}
		case len("Content-Length"):
			if strings.EqualFold(nama, "Content-Length") {
				n, sah := angkaBulat(nilai)
				if adaPanjang || !sah {
					return 400
				}
				adaPanjang, r.panjang = true, n
			}
		case len("Transfer-Encoding"):
			if strings.EqualFold(nama, "Transfer-Encoding") {
				if berpotong != "" || nilai == "" {
					return 400
				}
				berpotong = nilai
				continue
			}
		}
		if len(r.kepala) == maksBaris {
			return 431
		}
		r.kepala.tambah(nama, nilai)
	}
	if berpotong != "" {
		if lama || adaPanjang {
			return 400
		}
		if !strings.EqualFold(berpotong, "chunked") {
			return 501
		}
		r.panjang = -1
	}
	if !adaHost && !lama {
		return 400
	}
	r.izin = r.izin && r.panjang != 0
	r.tutup = r.tutup || lama && !terus
	return 0
}

func (r *permintaan) uraiAlamat() (sah bool) {
	if r.uri = r.alamat; r.uri[0] != '/' { // alamat lengkap, bentuk untuk proxy
		n := len("http://")
		if !strings.HasPrefix(strings.ToLower(r.uri), "http://") {
			if n++; !strings.HasPrefix(strings.ToLower(r.uri), "https://") {
				return false
			}
		}
		i := strings.IndexAny(r.uri[n:]+"/", "/?")
		if r.host = r.uri[n : n+i]; r.host == "" || !hostSah(r.host) {
			return false
		}
		if r.uri = r.uri[n+i:]; !strings.HasPrefix(r.uri, "/") {
			r.uri = "/" + r.uri
		}
	}
	jalur, args, _ := strings.Cut(r.uri, "?")
	r.args = args
	r.jalur, sah = uraiPersen(jalur)
	return sah && strings.IndexByte(r.jalur, 0) < 0
}

func uraiPersen(s string) (string, bool) {
	i := strings.IndexByte(s, '%')
	if i < 0 {
		return s, true
	}
	b := append(make([]byte, 0, len(s)), s[:i]...)
	for ; i < len(s); i++ {
		if s[i] != '%' {
			b = append(b, s[i])
			continue
		}
		if i+2 >= len(s) {
			return "", false
		}
		x, err := strconv.ParseUint(s[i+1:i+3], 16, 8)
		if err != nil {
			return "", false
		}
		b = append(b, byte(x))
		i += 2
	}
	return string(b), true
}

// angkaBulat hanya menerima angka, tanpa tanda dan spasi.
func angkaBulat(s string) (n int64, sah bool) {
	if s == "" || len(s) > 18 {
		return 0, false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int64(s[i]-'0')
	}
	return n, true
}

// ---- waktu dan status ----

const bentukWaktu = "Mon, 02 Jan 2006 15:04:05 GMT"

func bacaWaktu(s string) (t time.Time, err error) {
	for _, bentuk := range []string{bentukWaktu, time.RFC850, time.ANSIC} {
		if t, err = time.Parse(bentuk, s); err == nil {
			return t, nil
		}
	}
	return t, err
}

func namaStatus(n int) string {
	switch n {
	case 200:
		return "OK"
	case 201:
		return "Created"
	case 202:
		return "Accepted"
	case 203:
		return "Non-Authoritative Information"
	case 204:
		return "No Content"
	case 205:
		return "Reset Content"
	case 206:
		return "Partial Content"
	case 207:
		return "Multi-Status"
	case 208:
		return "Already Reported"
	case 226:
		return "IM Used"
	case 300:
		return "Multiple Choices"
	case 301:
		return "Moved Permanently"
	case 302:
		return "Found"
	case 303:
		return "See Other"
	case 304:
		return "Not Modified"
	case 305:
		return "Use Proxy"
	case 307:
		return "Temporary Redirect"
	case 308:
		return "Permanent Redirect"
	case 400:
		return "Bad Request"
	case 401:
		return "Unauthorized"
	case 402:
		return "Payment Required"
	case 403:
		return "Forbidden"
	case 404:
		return "Not Found"
	case 405:
		return "Method Not Allowed"
	case 406:
		return "Not Acceptable"
	case 407:
		return "Proxy Authentication Required"
	case 408:
		return "Request Timeout"
	case 409:
		return "Conflict"
	case 410:
		return "Gone"
	case 411:
		return "Length Required"
	case 412:
		return "Precondition Failed"
	case 413:
		return "Request Entity Too Large"
	case 414:
		return "Request URI Too Long"
	case 415:
		return "Unsupported Media Type"
	case 416:
		return "Requested Range Not Satisfiable"
	case 417:
		return "Expectation Failed"
	case 418:
		return "I'm a teapot"
	case 421:
		return "Misdirected Request"
	case 422:
		return "Unprocessable Entity"
	case 423:
		return "Locked"
	case 424:
		return "Failed Dependency"
	case 425:
		return "Too Early"
	case 426:
		return "Upgrade Required"
	case 428:
		return "Precondition Required"
	case 429:
		return "Too Many Requests"
	case 431:
		return "Request Header Fields Too Large"
	case 451:
		return "Unavailable For Legal Reasons"
	case 500:
		return "Internal Server Error"
	case 501:
		return "Not Implemented"
	case 502:
		return "Bad Gateway"
	case 503:
		return "Service Unavailable"
	case 504:
		return "Gateway Timeout"
	case 505:
		return "HTTP Version Not Supported"
	case 506:
		return "Variant Also Negotiates"
	case 507:
		return "Insufficient Storage"
	case 508:
		return "Loop Detected"
	case 510:
		return "Not Extended"
	case 511:
		return "Network Authentication Required"
	}
	return ""
}
