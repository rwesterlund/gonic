package imageutil

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDecodeLimitWebP(t *testing.T) {
	t.Parallel()
	// a 1x1 lossless webp
	data, err := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	require.NoError(t, err)

	img, err := DecodeLimit(bytes.NewReader(data), 1_000_000)
	require.NoError(t, err)
	require.Equal(t, image.Rect(0, 0, 1, 1), img.Bounds())
}

func TestDecodeLimitPixelCountOverflow(t *testing.T) {
	t.Parallel()
	if strconv.IntSize < 64 {
		t.Skip("int64 pixel count overflow requires 64-bit dimensions")
	}

	dimension := int64(1) << 32
	const magic = "gonic-test-pixel-overflow"
	image.RegisterFormat("gonic-test-pixel-overflow", magic,
		func(io.Reader) (image.Image, error) {
			return nil, errors.New("unexpected full image decode")
		},
		func(io.Reader) (image.Config, error) {
			return image.Config{Width: int(dimension), Height: int(dimension)}, nil
		},
	)

	img, err := DecodeLimit(strings.NewReader(magic), 1_000_000)
	require.EqualError(t, err, "image too large: 4294967296x4294967296")
	require.Nil(t, img)
}

func TestDecodeLimitPixelZero(t *testing.T) {
	t.Parallel()
	dimension := int64(0)
	const magic = "gonic-test-pixel-zero"
	image.RegisterFormat("gonic-test-pixel-zero", magic,
		func(io.Reader) (image.Image, error) {
			return nil, errors.New("unexpected full image decode")
		},
		func(io.Reader) (image.Config, error) {
			return image.Config{Width: int(dimension), Height: int(dimension)}, nil
		},
	)

	img, err := DecodeLimit(strings.NewReader(magic), 1_000_000)
	require.EqualError(t, err, "invalid dimensions: 0x0")
	require.Nil(t, img)
}
