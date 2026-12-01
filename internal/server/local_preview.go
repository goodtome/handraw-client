package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"github.com/yang0/handraw-client/internal/appdir"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	maxLocalPreviewSourceBytes = 50 << 20
	maxLocalPreviewWidth       = 960
)

func clampLocalPreviewWidth(w int) int {
	if w <= 0 {
		return 0
	}
	if w > maxLocalPreviewWidth {
		return maxLocalPreviewWidth
	}
	for _, bucket := range allowedRemoteThumbWidths {
		if w <= bucket {
			return bucket
		}
	}
	return maxLocalPreviewWidth
}

// serveLocalPreview writes a compressed JPEG preview (longest edge <= maxEdge,
// capped at 960px) cached under appdir.Cache()/local-preview, never mutating
// the original file on disk (#256).
func serveLocalPreview(w http.ResponseWriter, clean string, st os.FileInfo, reqW int) bool {
	maxEdge := clampLocalPreviewWidth(reqW)
	if maxEdge <= 0 || !isResizableImageExt(clean) || st.Size() <= 0 || st.Size() > maxLocalPreviewSourceBytes {
		return false
	}
	rawKey := fmt.Sprintf("v1\x00%s\x00%d\x00%d\x00%d", clean, st.ModTime().UnixNano(), st.Size(), maxEdge)
	sum := sha256.Sum256([]byte(rawKey))
	key := hex.EncodeToString(sum[:])
	cachePath := filepath.Join(appdir.Cache(), "local-preview", key[:2], key+".jpg")

	if data, err := os.ReadFile(cachePath); err == nil && len(data) > 0 {
		writeLocalPreviewBytes(w, data, maxEdge, "hit")
		return true
	}

	raw, err := os.ReadFile(clean)
	if err != nil {
		return false
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return false
	}
	b := src.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if srcW <= 0 || srcH <= 0 {
		return false
	}
	dstW, dstH := srcW, srcH
	if dstW > maxEdge || dstH > maxEdge {
		if dstW >= dstH {
			dstH = dstH * maxEdge / dstW
			dstW = maxEdge
		} else {
			dstW = dstW * maxEdge / dstH
			dstH = maxEdge
		}
		if dstW < 1 {
			dstW = 1
		}
		if dstH < 1 {
			dstH = 1
		}
	}

	var encoded bytes.Buffer
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	if err := jpeg.Encode(&encoded, dst, &jpeg.Options{Quality: 82}); err != nil {
		return false
	}
	out := encoded.Bytes()
	if len(out) == 0 {
		return false
	}

	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err == nil {
		if tmpFile, tErr := os.CreateTemp(filepath.Dir(cachePath), ".preview-*.tmp"); tErr == nil {
			tmpPath := tmpFile.Name()
			_, wErr := tmpFile.Write(out)
			cErr := tmpFile.Close()
			if wErr == nil && cErr == nil {
				if rErr := os.Rename(tmpPath, cachePath); rErr != nil {
					_ = os.Remove(tmpPath)
				}
			} else {
				_ = os.Remove(tmpPath)
			}
		}
	}

	writeLocalPreviewBytes(w, out, maxEdge, "miss")
	return true
}

func writeLocalPreviewBytes(w http.ResponseWriter, data []byte, maxEdge int, cacheStatus string) {
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Handraw-Preview-MaxEdge", strconv.Itoa(maxEdge))
	w.Header().Set("X-Handraw-Cache", cacheStatus)
	_, _ = w.Write(data)
}
