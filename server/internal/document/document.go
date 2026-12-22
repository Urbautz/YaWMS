// Package document says which files users may attach to records, and checks
// an uploaded file: its name, its size, and that its content is what its
// extension promises. Files that can carry macros or scripts are refused.
//
// The browser scales images over MaxImageSize down before it uploads them
// (web/src/core/imagescale.ts); here, larger ones are only refused.
package document

import (
	"archive/zip"
	"bytes"
	"errors"
	"image"
	_ "image/gif"  // DecodeConfig
	_ "image/jpeg" // DecodeConfig
	_ "image/png"  // DecodeConfig
	"io"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxSize is the largest file, in bytes (25 MB); kept equal to the
	// maximum of size in schema/collections/base.document.json (a test checks it).
	MaxSize = 25 << 20
	// MaxImageSize is the largest image, in bytes (5 MB).
	MaxImageSize = 5 << 20
	// MaxName is the longest file name, in characters.
	MaxName = 200
)

// Why a file is refused.
var (
	ErrName        = errors.New("the file name is not usable")
	ErrUnsupported = errors.New("files of this type are not allowed")
	ErrEmpty       = errors.New("the file is empty")
	ErrTooLarge    = errors.New("the file is too large")
	ErrImageSize   = errors.New("the image is too large")
	ErrContent     = errors.New("the content does not match the file type")
	ErrMacros      = errors.New("the file contains macros")
)

// Type is a file type users may attach.
type Type struct {
	// Name is the type as stored (base.document type): the extension, "jpg" for .jpeg.
	Name string
	// ContentType is what the file is served as, whatever the upload claimed.
	ContentType string
	// Image types are limited to MaxImageSize.
	Image bool
	// Inline types open in the browser; others are downloaded.
	Inline bool
}

const (
	ooxml = "application/vnd.openxmlformats-officedocument."
	odf   = "application/vnd.oasis.opendocument."
)

var types = []Type{
	{Name: "doc", ContentType: "application/msword"},
	{Name: "docx", ContentType: ooxml + "wordprocessingml.document"},
	{Name: "xls", ContentType: "application/vnd.ms-excel"},
	{Name: "xlsx", ContentType: ooxml + "spreadsheetml.sheet"},
	{Name: "ppt", ContentType: "application/vnd.ms-powerpoint"},
	{Name: "pptx", ContentType: ooxml + "presentationml.presentation"},
	{Name: "odt", ContentType: odf + "text"},
	{Name: "ods", ContentType: odf + "spreadsheet"},
	{Name: "odp", ContentType: odf + "presentation"},
	{Name: "pdf", ContentType: "application/pdf", Inline: true},
	{Name: "zpl", ContentType: "application/octet-stream"},
	{Name: "jpg", ContentType: "image/jpeg", Image: true, Inline: true},
	{Name: "png", ContentType: "image/png", Image: true, Inline: true},
	{Name: "gif", ContentType: "image/gif", Image: true, Inline: true},
	{Name: "webp", ContentType: "image/webp", Image: true, Inline: true},
	{Name: "bmp", ContentType: "image/bmp", Image: true, Inline: true},
}

// ByName returns the type stored as name.
func ByName(name string) (Type, bool) {
	for _, t := range types {
		if t.Name == name {
			return t, true
		}
	}
	return Type{}, false
}

// Check checks an uploaded file and returns its clean name and its type. The
// type of an image is what it really is: a WebP saved as photo.jpg is common
// and harmless.
func Check(name string, data []byte) (string, Type, error) {
	name, t, err := CheckName(name)
	if err != nil {
		return "", Type{}, err
	}
	switch {
	case len(data) == 0:
		return "", Type{}, ErrEmpty
	case len(data) > MaxSize:
		return "", Type{}, ErrTooLarge
	case t.Image && len(data) > MaxImageSize:
		return "", Type{}, ErrImageSize
	}
	if t.Image {
		real, ok := ByName(imageType(data))
		if !ok {
			return "", Type{}, ErrContent
		}
		return name, real, nil
	}
	if err := checkContent(t.Name, data); err != nil {
		return "", Type{}, err
	}
	return name, t, nil
}

// CheckName returns the file name without path and characters that hide or
// disguise it, shortened to MaxName, and the type its extension names.
func CheckName(name string) (string, Type, error) {
	if !utf8.ValidString(name) {
		return "", Type{}, ErrName
	}
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, name))
	ext := path.Ext(name)
	stem := strings.TrimSpace(strings.TrimSuffix(name, ext))
	if strings.Trim(stem, ". ") == "" {
		return "", Type{}, ErrName
	}
	key := strings.ToLower(strings.TrimPrefix(ext, "."))
	if key == "jpeg" {
		key = "jpg"
	}
	t, ok := ByName(key)
	if !ok {
		return "", Type{}, ErrUnsupported
	}
	if r := []rune(stem); len(r)+len(ext) > MaxName {
		stem = strings.TrimSpace(string(r[:MaxName-len(ext)]))
	}
	return stem + ext, t, nil
}

// imageType returns the image type of data, "" if it is none of ours.
func imageType(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("BM")) && len(data) > 26:
		return "bmp"
	case len(data) > 16 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "webp"
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 {
		return ""
	}
	if format == "jpeg" {
		return "jpg"
	}
	return format
}

var (
	oleMagic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}
	// oleMacros is the name of the storage that holds the macros of an old
	// Office file, as its directory writes it (UTF-16LE).
	oleMacros = utf16le("_VBA_PROJECT")
)

func utf16le(s string) []byte {
	out := make([]byte, 0, 2*len(s))
	for i := range len(s) {
		out = append(out, s[i], 0)
	}
	return out
}

func checkContent(typ string, data []byte) error {
	switch typ {
	case "pdf":
		if !bytes.Contains(data[:min(len(data), 1024)], []byte("%PDF-")) {
			return ErrContent
		}
	case "zpl":
		// Every label starts with ^XA (upper or lower case).
		if !bytes.Contains(data, []byte("^XA")) && !bytes.Contains(data, []byte("^xa")) {
			return ErrContent
		}
	case "doc", "xls", "ppt":
		if !bytes.HasPrefix(data, oleMagic) {
			return ErrContent
		}
		if bytes.Contains(data, oleMacros) {
			return ErrMacros
		}
	case "docx":
		return checkOOXML(data, "word/")
	case "xlsx":
		return checkOOXML(data, "xl/")
	case "pptx":
		return checkOOXML(data, "ppt/")
	case "odt", "ods", "odp":
		t, _ := ByName(typ)
		return checkODF(data, t.ContentType)
	default:
		return ErrUnsupported
	}
	return nil
}

// checkOOXML: a zip file with the parts of an Office document in dir. A
// password-protected one is no zip file, so it is refused: nobody can see
// what is in it.
func checkOOXML(data []byte, dir string) error {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return ErrContent
	}
	var types, parts bool
	for _, f := range z.File {
		name := strings.ToLower(f.Name)
		types = types || name == "[content_types].xml"
		parts = parts || strings.HasPrefix(name, dir)
		if path.Base(name) == "vbaproject.bin" {
			return ErrMacros
		}
	}
	if !types || !parts {
		return ErrContent
	}
	return nil
}

// checkODF: a zip file whose entry "mimetype" says contentType.
func checkODF(data []byte, contentType string) error {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return ErrContent
	}
	match := false
	for _, f := range z.File {
		base := path.Base(f.Name)
		switch {
		case f.Name == "mimetype":
			r, err := f.Open()
			if err != nil {
				return ErrContent
			}
			b, err := io.ReadAll(io.LimitReader(r, 200))
			_ = r.Close()
			if err != nil {
				return ErrContent
			}
			match = strings.TrimSpace(string(b)) == contentType
		case strings.HasSuffix(f.Name, "/"):
			// a directory
		case strings.HasPrefix(f.Name, "Scripts/"),
			// Without macros, Basic/ holds at most these empty indexes.
			strings.HasPrefix(f.Name, "Basic/") && base != "script-lc.xml" && base != "script-lb.xml":
			return ErrMacros
		}
	}
	if !match {
		return ErrContent
	}
	return nil
}
