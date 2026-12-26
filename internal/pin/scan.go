package pin

import (
	"image"

	rb "github.com/gox-projects/gox-backend/rust/go"
)

// Barcode 为识别出的二维码/条形码。
type Barcode = rb.Barcode

// ScanBarcodes 识别图中所有二维码（支持一图多码）。
func ScanBarcodes(img image.Image) ([]Barcode, error) { return rb.DetectBarcodes(img) }

// GenerateQRCode 生成二维码位图。
func GenerateQRCode(content string, size int) (*image.RGBA, error) {
	return rb.RenderQRCode(content, size)
}
