package server

import (
	"encoding/base64"
	"errors"

	"github.com/skip2/go-qrcode"
)

// EncodeQRCodeDataURL renders text as a PNG QR code and returns it as a data:image/png;base64 URL. It is stateless:
// the renderer passes the pairing URI from the createPairingInvitation result, and Go only draws it.
func (a *App) EncodeQRCodeDataURL(text string) (string, error) {
	if text == "" {
		return "", errors.New("qr: text is empty")
	}
	png, err := qrcode.Encode(text, qrcode.Medium, 256)
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png), nil
}
