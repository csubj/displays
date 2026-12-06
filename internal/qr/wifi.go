// Wi-Fi join QR payloads.
//
// The format is the de-facto one phone cameras recognise, not an ISO standard:
// the ZXing project documented it and Android, iOS and most scanners follow it.
//
//	WIFI:T:<auth>;S:<ssid>;P:<password>;H:<true|false>;;
//
// SSID and password are escaped with a backslash for the characters that would
// otherwise end a field, so a password containing ";" or ":" survives the
// round trip. Getting this wrong is silent: the phone joins with a truncated
// password and the user blames the panel.
package qr

import (
	"fmt"
	"strings"
)

// Wifi describes one network for a join QR code.
type Wifi struct {
	// SSID is the network name, 1-32 bytes.
	SSID string
	// Password is the passphrase; empty only when Auth is AuthNone.
	Password string
	// Auth is the security type: "WPA" (also used for WPA2/WPA3), "WEP" or
	// "nopass". Empty means WPA.
	Auth string
	// Hidden marks the network as not broadcasting its SSID.
	Hidden bool
}

const (
	AuthWPA    = "WPA"
	AuthWEP    = "WEP"
	AuthNone   = "nopass"
	maxSSIDLen = 32
)

// String renders the WIFI: payload. It returns an error for a network a phone
// could not join: an empty SSID, or a password missing where one is required.
func (w Wifi) String() (string, error) {
	ssid := strings.TrimSpace(w.SSID)
	if ssid == "" {
		return "", fmt.Errorf("qr: wifi ssid is required")
	}
	if len(ssid) > maxSSIDLen {
		return "", fmt.Errorf("qr: wifi ssid is %d bytes, the maximum is %d", len(ssid), maxSSIDLen)
	}
	auth := strings.ToUpper(strings.TrimSpace(w.Auth))
	switch auth {
	case "":
		auth = AuthWPA
	case "WPA2", "WPA3", "WPA2/WPA3":
		auth = AuthWPA
	case AuthWPA, AuthWEP:
	case "NONE", "NOPASS":
		auth = AuthNone
	default:
		return "", fmt.Errorf("qr: wifi auth %q is not WPA, WEP or nopass", w.Auth)
	}
	if auth != AuthNone && w.Password == "" {
		return "", fmt.Errorf("qr: wifi password is required for %s (use auth %q for an open network)", auth, AuthNone)
	}

	var b strings.Builder
	b.WriteString("WIFI:T:" + auth + ";")
	b.WriteString("S:" + escape(ssid) + ";")
	b.WriteString("P:" + escape(w.Password) + ";")
	if w.Hidden {
		b.WriteString("H:true;")
	}
	b.WriteString(";")
	return b.String(), nil
}

// escape protects the characters that delimit fields. Backslash goes first,
// so an escaped delimiter is not escaped twice.
func escape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\\', ';', ',', ':', '"':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
