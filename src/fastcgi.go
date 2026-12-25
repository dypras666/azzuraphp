package main

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
)

// Nomor jenis rekaman di protokol FastCGI.
const (
	cgiMulai   = 1
	cgiSelesai = 3
	cgiParam   = 4
	cgiMasuk   = 5
	cgiKeluar  = 6
)

const maksRekaman = 65528 // isi satu rekaman, kelipatan delapan

func kepalaRekaman(jenis byte, panjang int) [8]byte {
	return [8]byte{1, jenis, 0, 1, byte(panjang >> 8), byte(panjang)}
}

// tulisRekaman memecah isi menjadi rekaman FastCGI, lalu menutupnya dengan rekaman kosong.
func tulisRekaman(b *bytes.Buffer, jenis byte, isi []byte) {
	for len(isi) > 0 {
		n := min(len(isi), maksRekaman)
		k := kepalaRekaman(jenis, n)
		b.Write(k[:])
		b.Write(isi[:n])
		isi = isi[n:]
	}
	k := kepalaRekaman(jenis, 0)
	b.Write(k[:])
}

// kirimMasukan meneruskan kiriman yang ditaruh di disk.
func kirimMasukan(c io.Writer, f io.Reader) {
	b := make([]byte, 8+32<<10)
	for {
		n, err := io.ReadFull(f, b[8:])
		if n > 0 {
			k := kepalaRekaman(cgiMasuk, n)
			copy(b, k[:])
			if _, e := c.Write(b[:8+n]); e != nil {
				return
			}
		}
		if err != nil {
			break
		}
	}
	k := kepalaRekaman(cgiMasuk, 0)
	_, _ = c.Write(k[:])
}

func tambahParam(b []byte, nama, nilai string) []byte {
	for _, n := range [2]int{len(nama), len(nilai)} {
		if n < 128 {
			b = append(b, byte(n))
		} else {
			b = binary.BigEndian.AppendUint32(b, uint32(n)|1<<31)
		}
	}
	return append(append(b, nama...), nilai...)
}

// asal adalah siapa pengunjungnya dan lewat mana ia masuk.
type asal struct{ ip, port, nama, portTuju, sini, skema string }

func asalnya(r *http.Request) asal {
	a := asal{nama: r.Host, skema: "http"}
	a.ip, a.port, _ = net.SplitHostPort(r.RemoteAddr)
	if h, q, err := net.SplitHostPort(r.Host); err == nil {
		a.nama, a.portTuju = h, q
	}
	if x, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		a.sini, a.portTuju, _ = net.SplitHostPort(x.String())
	}
	// Kepala ini bisa dikarang pengunjung, jadi hanya dipercaya dari mesin sendiri, misalnya dari Cloudflare Tunnel.
	if x := net.ParseIP(a.ip); x != nil && x.IsLoopback() {
		if asli, err := netip.ParseAddr(r.Header.Get("Cf-Connecting-Ip")); err == nil {
			a.ip, a.port = asli.Unmap().String(), ""
		}
		if strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			a.skema, a.portTuju = "https", "443"
		}
	}
	return a
}

// param menyusun variabel yang dibaca PHP di $_SERVER. Yang dari .htaccess ditulis dulu, supaya tidak menimpa yang pokok.
func (s *situs) param(b []byte, r *http.Request, t *tujuan, panjang int64) []byte {
	p := func(nama, nilai string) { b = tambahParam(b, nama, nilai) }
	for nama, nilai := range t.env {
		p(nama, nilai)
	}
	if t.php != "" {
		p("PHP_VALUE", t.php)
	}
	if t.pengguna != "" {
		p("AUTH_TYPE", "Basic")
		p("REMOTE_USER", t.pengguna)
	}
	a := t.asal
	if a == nil {
		x := asalnya(r)
		a = &x
	}
	if a.sini != "" {
		p("SERVER_ADDR", a.sini)
	}
	if a.skema == "https" {
		p("HTTPS", "on")
	}
	alamat := r.RequestURI
	if !strings.HasPrefix(alamat, "/") {
		alamat = r.URL.RequestURI()
	}
	p("GATEWAY_INTERFACE", "CGI/1.1")
	p("SERVER_SOFTWARE", "azzuraphp")
	p("SERVER_PROTOCOL", r.Proto)
	p("SERVER_NAME", a.nama)
	p("SERVER_PORT", a.portTuju)
	p("REQUEST_SCHEME", a.skema)
	p("REQUEST_METHOD", r.Method)
	p("REQUEST_URI", alamat)
	p("QUERY_STRING", t.args)
	p("DOCUMENT_ROOT", s.folder)
	p("DOCUMENT_URI", t.skrip+t.sisa)
	p("SCRIPT_NAME", t.skrip)
	p("SCRIPT_FILENAME", s.folder+t.skrip)
	if t.sisa != "" {
		p("PATH_INFO", t.sisa)
	}
	p("REMOTE_ADDR", a.ip)
	p("REMOTE_PORT", a.port)
	p("REDIRECT_STATUS", cmp.Or(t.env["REDIRECT_STATUS"], "200"))
	p("CONTENT_TYPE", r.Header.Get("Content-Type"))
	if panjang > 0 {
		p("CONTENT_LENGTH", strconv.FormatInt(panjang, 10))
	} else {
		p("CONTENT_LENGTH", "")
	}
	p("HTTP_HOST", r.Host)
	for k, v := range r.Header {
		// Garis bawah ditolak supaya X_Real_IP tidak bisa menyamar sebagai X-Real-IP. Proxy ditolak karena dibaca sebagai HTTP_PROXY.
		if strings.Contains(k, "_") || k == "Proxy" || k == "Content-Type" || k == "Content-Length" {
			continue
		}
		pisah := ", "
		if k == "Cookie" {
			pisah = "; "
		}
		p("HTTP_"+strings.ReplaceAll(strings.ToUpper(k), "-", "_"), strings.Join(v, pisah))
	}
	return b
}

// jawabanCGI membaca jawaban PHP-FPM. Rekaman selain isi jawabannya dilewati.
type jawabanCGI struct {
	r           *bufio.Reader
	sisa, isian int
	selesai     bool
}

func (j *jawabanCGI) Read(b []byte) (int, error) {
	for j.sisa == 0 {
		if j.selesai {
			return 0, io.EOF
		}
		if _, err := j.r.Discard(j.isian); err != nil {
			return 0, putusCGI(err)
		}
		j.isian = 0
		k, err := j.r.Peek(8)
		if err != nil {
			return 0, putusCGI(err)
		}
		jenis, panjang, isian := k[1], int(k[4])<<8|int(k[5]), int(k[6])
		_, _ = j.r.Discard(8)
		switch jenis {
		case cgiKeluar:
			j.sisa, j.isian = panjang, isian
		case cgiSelesai:
			j.selesai = true
		default:
			j.isian = panjang + isian
		}
	}
	n, err := j.r.Read(b[:min(len(b), j.sisa)])
	j.sisa -= n
	if err != nil {
		err = putusCGI(err)
	}
	return n, err
}

// putusCGI: sambungan yang berakhir sebelum rekaman penutup berarti pekerjanya mati di tengah jalan.
func putusCGI(err error) error {
	if err == io.EOF {
		return errors.New("pekerja PHP mati di tengah jalan")
	}
	return err
}
