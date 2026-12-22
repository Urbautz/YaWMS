package document

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"slices"
	"strings"
	"testing"
)

// zipOf makes a zip file of "name=content" entries.
func zipOf(t *testing.T, files ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, f := range files {
		name, content, _ := strings.Cut(f, "=")
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(content))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func encoded(t *testing.T, enc func(*bytes.Buffer, image.Image) error) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := enc(&b, image.NewRGBA(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestCheck(t *testing.T) {
	jpg := encoded(t, func(b *bytes.Buffer, m image.Image) error { return jpeg.Encode(b, m, nil) })
	pngs := encoded(t, func(b *bytes.Buffer, m image.Image) error { return png.Encode(b, m) })
	gifs := encoded(t, func(b *bytes.Buffer, m image.Image) error { return gif.Encode(b, m, nil) })
	webp := []byte("RIFF\x20\x00\x00\x00WEBPVP8 xxxxxxxxxxxx")
	bmp := append([]byte("BM"), make([]byte, 60)...)
	ole := append(bytes.Clone(oleMagic), make([]byte, 600)...)
	docx := zipOf(t, "[Content_Types].xml=<x/>", "word/document.xml=<x/>")
	odt := "mimetype=application/vnd.oasis.opendocument.text"

	for _, tt := range []struct {
		name string
		data []byte
		typ  string
		err  error
	}{
		{"manual.pdf", []byte("%PDF-1.7 ..."), "pdf", nil},
		{"manual.PDF", []byte("%PDF-1.7 ..."), "pdf", nil},
		{"label.zpl", []byte("^XA^FO20,20^FDHi^FS^XZ"), "zpl", nil},
		{"a.jpg", jpg, "jpg", nil},
		{"a.jpeg", jpg, "jpg", nil},
		{"a.png", pngs, "png", nil},
		{"a.gif", gifs, "gif", nil},
		{"a.webp", webp, "webp", nil},
		{"a.bmp", bmp, "bmp", nil},
		{"saved-from-web.jpg", webp, "webp", nil}, // the real type counts
		{"a.doc", ole, "doc", nil},
		{"a.xls", ole, "xls", nil},
		{"a.ppt", ole, "ppt", nil},
		{"a.docx", docx, "docx", nil},
		{"a.xlsx", zipOf(t, "[Content_Types].xml=", "xl/workbook.xml="), "xlsx", nil},
		{"a.pptx", zipOf(t, "[Content_Types].xml=", "ppt/presentation.xml="), "pptx", nil},
		{"a.odt", zipOf(t, odt, "content.xml=", "Basic/script-lc.xml="), "odt", nil},
		{"a.ods", zipOf(t, "mimetype=application/vnd.oasis.opendocument.spreadsheet"), "ods", nil},
		{"a.odp", zipOf(t, "mimetype=application/vnd.oasis.opendocument.presentation"), "odp", nil},

		{"setup.exe", []byte("MZ"), "", ErrUnsupported},
		{"icon.svg", []byte("<svg/>"), "", ErrUnsupported},
		{"macro.docm", docx, "", ErrUnsupported},
		{"noextension", jpg, "", ErrUnsupported},
		{"setup.pdf", []byte("MZ\x90"), "", ErrContent},
		{"setup.jpg", []byte("MZ\x90"), "", ErrContent},
		{"setup.zpl", []byte("MZ\x90"), "", ErrContent},
		{"setup.doc", []byte("MZ\x90"), "", ErrContent},
		{"locked.docx", ole, "", ErrContent}, // password-protected
		{"sheet.docx", zipOf(t, "[Content_Types].xml=", "xl/workbook.xml="), "", ErrContent},
		{"any.docx", zipOf(t, "a.txt=x"), "", ErrContent},
		{"text.ods", zipOf(t, odt), "", ErrContent},
		{"m.docx", zipOf(t, "[Content_Types].xml=", "word/vbaProject.bin="), "", ErrMacros},
		{"m.xls", append(bytes.Clone(ole), oleMacros...), "", ErrMacros},
		{"m.odt", zipOf(t, odt, "Basic/Standard/Module1.xml="), "", ErrMacros},
		{"empty.pdf", nil, "", ErrEmpty},
		{"big.pdf", append([]byte("%PDF-"), make([]byte, MaxSize)...), "", ErrTooLarge},
		{"big.png", append(bytes.Clone(pngs), make([]byte, MaxImageSize)...), "", ErrImageSize},
	} {
		_, typ, err := Check(tt.name, tt.data)
		if !errors.Is(err, tt.err) || typ.Name != tt.typ {
			t.Errorf("%s: %q, %v; want %q, %v", tt.name, typ.Name, err, tt.typ, tt.err)
		}
	}
}

func TestCheckName(t *testing.T) {
	long := strings.Repeat("ä", 300)
	for in, want := range map[string]string{
		`C:\Users\anna\manual.pdf`: "manual.pdf",
		"../../etc/manual.pdf":     "manual.pdf",
		"Prüf bericht.PDF":         "Prüf bericht.PDF",
		"a\r\nb\x00.pdf":           "ab.pdf",
		"fdp.\u202egpj.pdf":        "fdp.gpj.pdf",
		long + ".pdf":              long[:2*196] + ".pdf",
		"":                         "",
		".pdf":                     "",
		" .. .pdf":                 "",
		"\xff.pdf":                 "",
	} {
		got, _, err := CheckName(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("CheckName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

// TestSchema: base.document allows exactly these types and sizes.
func TestSchema(t *testing.T) {
	b, err := os.ReadFile("../../schema/collections/base.document.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		JSONSchema struct {
			Properties struct {
				Type struct{ Enum []string }
				Size struct{ Maximum int }
				Name struct{ MaxLength int }
			}
		}
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, x := range types {
		names = append(names, x.Name)
	}
	p := f.JSONSchema.Properties
	if !slices.Equal(p.Type.Enum, names) || p.Size.Maximum != MaxSize || p.Name.MaxLength != MaxName {
		t.Errorf("schema: %+v; want types %v, size %d, name %d", p, names, MaxSize, MaxName)
	}
}
