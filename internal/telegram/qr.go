package telegram

import (
	"fmt"

	qrcode "github.com/skip2/go-qrcode"
)

// Big enough to scan from another phone's screen at the door.
const qrSize = 512

// QR returns a PNG of the ticket code, with error correction level M and the
// standard quiet zone of four modules.
func QR(ticketCode string) ([]byte, error) {
	png, err := qrcode.Encode(ticketCode, qrcode.Medium, qrSize)
	if err != nil {
		// The library's message is not passed on: it could quote the code.
		return nil, fmt.Errorf("telegram: cannot draw a QR code of %d bytes", len(ticketCode))
	}
	return png, nil
}
