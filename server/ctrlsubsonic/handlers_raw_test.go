package ctrlsubsonic

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.senan.xyz/gonic/cache"
)

func TestCoverCacheExtMatchesEncode(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	require.NoError(t, coverCacheEncode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	_, format, err := image.DecodeConfig(&buf)
	require.NoError(t, err)
	require.Equal(t, coverCacheExt, "."+format)
}

func TestGetCoverArtSourceChanged(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.contr.coverCache = cache.New(t.TempDir(), 10)

	coverPath := filepath.Join(f.m.TmpDir(), "m-0", "artist-a", "album-ab", "cover.png")
	writeCover := func(c color.Color, encode func(io.Writer, image.Image) error, modTime time.Time) {
		img := image.NewRGBA(image.Rect(0, 0, 4, 4))
		for x := range 4 {
			for y := range 4 {
				img.Set(x, y, c)
			}
		}
		file, err := os.Create(coverPath)
		require.NoError(t, err)
		require.NoError(t, encode(file, img))
		require.NoError(t, file.Close())
		require.NoError(t, os.Chtimes(coverPath, modTime, modTime))
	}
	getCover := func(size int) color.RGBA {
		w, r := makeHTTPMock(url.Values{"id": {f.albumAB.SID().String()}, "size": {fmt.Sprint(size)}}, f.admin)
		require.Nil(t, f.contr.ServeGetCoverArt(w, r))
		img, _, err := image.Decode(w.Body)
		require.NoError(t, err)
		return color.RGBAModel.Convert(img.At(0, 0)).(color.RGBA)
	}

	writeCover(color.RGBA{R: 255, A: 255}, png.Encode, time.Now().Add(-2*time.Hour))
	for _, size := range []int{2, 600} {
		c := getCover(size)
		require.Greater(t, c.R, c.B)
	}

	entries, err := os.ReadDir(f.contr.coverCache.Path())
	require.NoError(t, err)
	for _, entry := range entries {
		cachedAt := time.Now().Add(-time.Hour)
		require.NoError(t, os.Chtimes(filepath.Join(f.contr.coverCache.Path(), entry.Name()), cachedAt, cachedAt))
	}

	jpegEncode := func(w io.Writer, img image.Image) error { return jpeg.Encode(w, img, nil) }
	writeCover(color.RGBA{B: 255, A: 255}, jpegEncode, time.Now().Add(-3*time.Hour))
	for _, size := range []int{2, 600} {
		c := getCover(size)
		require.Greater(t, c.B, c.R)
	}
}

// a folder and the tag album in it give the same cover file
func TestGetCoverArtFolderAndAlbum(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.contr.coverCache = cache.New(t.TempDir(), 10)

	coverPath := filepath.Join(f.m.TmpDir(), "m-0", "artist-a", "album-ab", "cover.png")
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for x := range 4 {
		for y := range 4 {
			img.Set(x, y, color.RGBA{G: 255, A: 255})
		}
	}
	file, err := os.Create(coverPath)
	require.NoError(t, err)
	require.NoError(t, png.Encode(file, img))
	require.NoError(t, file.Close())

	for _, id := range []string{f.folderAB.SID().String(), f.albumAB.SID().String()} {
		w, r := makeHTTPMock(url.Values{"id": {id}, "size": {"2"}}, f.admin)
		require.Nil(t, f.contr.ServeGetCoverArt(w, r), id)
		got, _, err := image.Decode(w.Body)
		require.NoError(t, err, id)
		c := color.RGBAModel.Convert(got.At(0, 0)).(color.RGBA)
		require.Greater(t, c.G, c.R, id)
	}
}

// ids are reassigned when the database is rebuilt, but the cover cache stays. a cached cover must not
// be served for an id that has come to mean something else
func TestGetCoverArtIDReassigned(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.contr.coverCache = cache.New(t.TempDir(), 10)

	dir := filepath.Join(f.m.TmpDir(), "m-0", "artist-a", "album-ab")
	writeCover := func(name string, c color.Color) {
		img := image.NewRGBA(image.Rect(0, 0, 4, 4))
		for x := range 4 {
			for y := range 4 {
				img.Set(x, y, c)
			}
		}
		file, err := os.Create(filepath.Join(dir, name))
		require.NoError(t, err)
		require.NoError(t, png.Encode(file, img))
		require.NoError(t, file.Close())
	}
	getCover := func(size int) color.RGBA {
		w, r := makeHTTPMock(url.Values{"id": {f.folderAB.SID().String()}, "size": {fmt.Sprint(size)}}, f.admin)
		require.Nil(t, f.contr.ServeGetCoverArt(w, r))
		img, _, err := image.Decode(w.Body)
		require.NoError(t, err)
		return color.RGBAModel.Convert(img.At(0, 0)).(color.RGBA)
	}

	// both exist before anything is cached, so file times can't tell them apart
	writeCover("cover.png", color.RGBA{R: 255, A: 255})
	writeCover("other.png", color.RGBA{B: 255, A: 255})

	for _, size := range []int{2, 600} {
		c := getCover(size)
		require.Greater(t, c.R, c.B)
	}

	require.NoError(t, f.dbc.Model(&f.folderAB).UpdateColumn("cover", "other.png").Error)
	for _, size := range []int{2, 600} {
		c := getCover(size)
		require.Greater(t, c.B, c.R, "size %d", size)
	}
}
