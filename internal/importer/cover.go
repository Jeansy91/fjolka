package importer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // registered for DecodeConfig
	_ "image/png"  // registered for DecodeConfig
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.senan.xyz/taglib"
)

// Where an album's cover goes.
const (
	CoverFolder   = "folder"   // cover.jpg in the album folder
	CoverEmbedded = "embedded" // inside every audio file
	CoverBoth     = "both"
)

// ValidCoverMode reports whether m is a known cover mode.
func ValidCoverMode(m string) bool { return m == CoverFolder || m == CoverEmbedded || m == CoverBoth }

// MaxEmbeddedPx is the longest edge of an embedded cover.
const MaxEmbeddedPx = 1000

const (
	maxCoverBytes = 16 << 20
	// A JPEG that is small enough is embedded as it is, without a second lossy pass.
	keepJPEGBytes = 700 << 10
)

// ErrNoCover means the source holds no usable image.
var ErrNoCover = errors.New("no cover image")

// Encoder turns an image into a JPEG no longer than maxPx on its longer edge
// (0: keep the size). It is ffmpeg in practice; nil means unavailable.
type Encoder interface {
	JPEG(ctx context.Context, img []byte, maxPx int) ([]byte, error)
}

// CoverPlan says what happens to the cover of one album folder. It is plain
// data: nothing has been written when you hold one.
type CoverPlan struct {
	// Source is the image file to use, or an audio file with embedded art.
	Source string
	// Folder is the file to write (cover.jpg), "" if the folder is left alone.
	Folder string
	// Embed lists the audio files that get the cover as their only picture.
	Embed []string
	// BeforeReplace, when set, is asked before the audio file path is replaced
	// by tmp, its copy with the cover. An error leaves the file as it is.
	BeforeReplace func(path, tmp string) error
}

// Empty reports whether the plan changes nothing.
func (p CoverPlan) Empty() bool { return p.Folder == "" && len(p.Embed) == 0 }

// PlanCover decides where the cover of the album in dir goes. An existing
// cover file in the folder is kept unless overwrite is set.
func PlanCover(source, dir string, audio []string, mode string, overwrite bool) CoverPlan {
	p := CoverPlan{Source: source}
	if source == "" {
		return p
	}
	if mode == CoverFolder || mode == CoverBoth {
		if overwrite || !hasCoverFile(dir) {
			p.Folder = filepath.Join(dir, "cover.jpg")
		}
	}
	if mode == CoverEmbedded || mode == CoverBoth {
		p.Embed = audio
	}
	return p
}

// HasCoverFile reports whether dir holds a cover image (cover.jpg, folder.png, ...).
func HasCoverFile(dir string) bool { return CoverFile(dir) != "" }

// CoverFile returns the cover image of a folder (cover.jpg, folder.png, ...), or "".
func CoverFile(dir string) string {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		ext := strings.ToLower(filepath.Ext(e.Name()))
		stem := strings.ToLower(strings.TrimSuffix(e.Name(), filepath.Ext(e.Name())))
		if e.Type().IsRegular() && (ext == ".jpg" || ext == ".jpeg" || ext == ".png" || ext == ".webp") && slices.Contains(coverStems, stem) {
			return filepath.Join(dir, e.Name())
		}
	}
	return ""
}

func hasCoverFile(dir string) bool { return HasCoverFile(dir) }

// CoverResult is what ApplyCover did.
type CoverResult struct {
	// Folder is true if the cover file was written.
	Folder bool
	// Embedded counts the audio files that were changed.
	Embedded int
}

// Changed reports whether any file was written.
func (r CoverResult) Changed() bool { return r.Folder || r.Embedded > 0 }

// LoadCover reads the image of a cover source: an image file, or the first
// picture of an audio file.
func LoadCover(path string) ([]byte, error) {
	if IsAudio(path) {
		b, err := taglib.ReadImage(path)
		if err != nil {
			return nil, err
		}
		if len(b) == 0 {
			return nil, ErrNoCover
		}
		return b, nil
	}
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if fi.Size() > maxCoverBytes || fi.Size() == 0 {
		return nil, ErrNoCover
	}
	return os.ReadFile(path) //nolint:gosec // chosen by the artwork system or found in the download
}

func isJPEG(b []byte) bool { return len(b) > 3 && b[0] == 0xff && b[1] == 0xd8 && b[2] == 0xff }
func isPNG(b []byte) bool  { return bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")) }

// ApplyCover carries out a plan. Every file is written under a temporary name
// and renamed, so a crash never leaves half a file. Audio files that are
// hard links of something else get their own copy first, which makes this safe
// for files a torrent client still seeds. An embedded cover replaces all
// pictures the file had. id names the temporary files.
func ApplyCover(ctx context.Context, p CoverPlan, enc Encoder, id int64) (CoverResult, error) {
	var res CoverResult
	if p.Empty() {
		return res, nil
	}
	img, err := LoadCover(p.Source)
	if err != nil {
		return res, fmt.Errorf("cover %s: %w", filepath.Base(p.Source), err)
	}
	if !isJPEG(img) && !isPNG(img) && enc == nil {
		return res, fmt.Errorf("cover %s: %w", filepath.Base(p.Source), ErrNoCover)
	}
	var errs []error
	if p.Folder != "" {
		data, name := img, p.Folder
		switch {
		case isJPEG(img):
		case enc != nil:
			if data, err = enc.JPEG(ctx, img, 0); err != nil {
				if isPNG(img) { // no converter after all: keep the PNG
					data, name = img, strings.TrimSuffix(p.Folder, filepath.Ext(p.Folder))+".png"
				} else {
					errs = append(errs, fmt.Errorf("convert cover: %w", err))
					data = nil
				}
			}
		case isPNG(img):
			name = strings.TrimSuffix(p.Folder, filepath.Ext(p.Folder)) + ".png"
		}
		if data != nil {
			if err := writeFileAtomic(name, data, id); err != nil {
				errs = append(errs, err)
			} else {
				res.Folder = true
			}
		}
	}
	if len(p.Embed) > 0 {
		emb, err := embeddable(ctx, img, enc)
		if err != nil {
			return res, errors.Join(append(errs, err)...)
		}
		for _, f := range p.Embed {
			if ctx.Err() != nil {
				break
			}
			changed, err := embedCover(f, emb, id, p.BeforeReplace)
			if err != nil {
				errs = append(errs, fmt.Errorf("embed cover in %s: %w", filepath.Base(f), err))
				continue
			}
			if changed {
				res.Embedded++
			}
		}
	}
	return res, errors.Join(errs...)
}

// embeddable returns the image as it gets embedded: a JPEG of at most
// MaxEmbeddedPx. A JPEG that is small enough stays untouched.
func embeddable(ctx context.Context, img []byte, enc Encoder) ([]byte, error) {
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(img)); err == nil && (isJPEG(img) || isPNG(img)) {
		small := max(cfg.Width, cfg.Height) <= MaxEmbeddedPx
		if isJPEG(img) && small && len(img) <= keepJPEGBytes {
			return img, nil
		}
		if enc == nil && small && len(img) <= keepJPEGBytes*3 {
			return img, nil
		}
	}
	if enc == nil {
		return nil, fmt.Errorf("%w: no image converter, the cover is too large to embed as it is", ErrNoCover)
	}
	out, err := enc.JPEG(ctx, img, MaxEmbeddedPx)
	if err != nil {
		return nil, fmt.Errorf("convert cover: %w", err)
	}
	return out, nil
}

func writeFileAtomic(path string, data []byte, id int64) error {
	tmp := filepath.Join(filepath.Dir(path), fmt.Sprintf(".fjolka-%d-%s", id, filepath.Base(path)))
	if err := os.WriteFile(tmp, data, 0o644); err != nil { //nolint:gosec // library files must stay readable by players, Samba and the scanner
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// embedCover makes img the only picture of the audio file. It reports whether
// the file changed; one that carries exactly this picture already is left alone.
func embedCover(path string, img []byte, id int64, beforeReplace func(path, tmp string) error) (bool, error) {
	if cur, err := taglib.ReadImage(path); err == nil && bytes.Equal(cur, img) {
		if more, err := taglib.ReadImageOptions(path, 1); err == nil && len(more) == 0 {
			return false, nil
		}
	}
	tmp := filepath.Join(filepath.Dir(path), fmt.Sprintf(".fjolka-%d-%s", id, filepath.Base(path)))
	if err := copyFile(path, tmp); err != nil {
		_ = os.Remove(tmp)
		return false, err
	}
	fail := func(err error) (bool, error) {
		_ = os.Remove(tmp)
		return false, err
	}
	for range 16 { // clear every picture, the first slot each time
		cur, err := taglib.ReadImage(tmp)
		if err != nil {
			return fail(err)
		}
		if len(cur) == 0 {
			break
		}
		if err := taglib.WriteImageOptions(tmp, nil, 0, "Front Cover", "", ""); err != nil {
			return fail(err)
		}
	}
	if err := taglib.WriteImageOptions(tmp, img, 0, "Front Cover", "", ""); err != nil {
		return fail(err)
	}
	if st, err := os.Stat(path); err == nil {
		_ = os.Chmod(tmp, st.Mode())
	}
	if beforeReplace != nil {
		if err := beforeReplace(path, tmp); err != nil {
			return fail(err)
		}
	}
	if err := os.Rename(tmp, path); err != nil {
		return fail(err)
	}
	return true, nil
}
