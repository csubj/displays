// QR payloads for the things a phone can act on.
//
// A QR symbol is just a string: the scanner decides what to do with it. These
// builders exist so a caller never has to remember the syntax or the escaping
// rules, because both fail silently — a mis-escaped password still scans, it
// just joins with the wrong credentials.
//
// Every payload here is deliberately compact. A 64x64 panel caps a byte-mode
// payload at 230 bytes (ECC L) and 180 bytes (ECC M), which rules out the big
// formats: a full vCard is usually too large, so contacts use MECARD, the
// QR-native format that says the same thing in about a third of the space.
package qr

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// Payload is one thing to encode. Exactly one field must be set.
type Payload struct {
	// Text is any string, including a URL. The scanner shows it, opens it, or
	// offers to search for it.
	Text string
	// Wifi is a network join code.
	Wifi *Wifi
	// Contact is a MECARD address card.
	Contact *Contact
	// Tel is a phone number for the dialler.
	Tel string
	// SMS is a number and a pre-filled message.
	SMS *SMS
	// Email is a mailto: link with an optional subject and body.
	Email *Email
	// Geo is a map pin.
	Geo *Geo
}

// String renders the payload, rejecting a request with no payload or with more
// than one.
func (p Payload) String() (string, error) {
	set := make([]string, 0, 7)
	if strings.TrimSpace(p.Text) != "" {
		set = append(set, "text")
	}
	if p.Wifi != nil {
		set = append(set, "wifi")
	}
	if p.Contact != nil {
		set = append(set, "contact")
	}
	if strings.TrimSpace(p.Tel) != "" {
		set = append(set, "tel")
	}
	if p.SMS != nil {
		set = append(set, "sms")
	}
	if p.Email != nil {
		set = append(set, "email")
	}
	if p.Geo != nil {
		set = append(set, "geo")
	}
	switch len(set) {
	case 0:
		return "", fmt.Errorf("qr: one of text, wifi, contact, tel, sms, email or geo is required")
	case 1:
	default:
		return "", fmt.Errorf("qr: set only one payload, got %s", strings.Join(set, ", "))
	}

	switch {
	case strings.TrimSpace(p.Text) != "":
		return strings.TrimSpace(p.Text), nil
	case p.Wifi != nil:
		return p.Wifi.String()
	case p.Contact != nil:
		return p.Contact.String()
	case strings.TrimSpace(p.Tel) != "":
		return telPayload(p.Tel)
	case p.SMS != nil:
		return p.SMS.String()
	case p.Email != nil:
		return p.Email.String()
	case p.Geo != nil:
		return p.Geo.String()
	}
	return "", fmt.Errorf("qr: no payload")
}

// Contact is a MECARD address card: the compact QR-native equivalent of a
// vCard. Only the fields a panel-sized symbol can hold are offered.
type Contact struct {
	// Name is the display name. MECARD splits it into last and first name on
	// a comma, so "Doe,John" is also accepted.
	Name string
	// Org is the organisation or company.
	Org string
	// Tel is a phone number.
	Tel string
	// Email is an address.
	Email string
	// URL is a web address.
	URL string
	// Address is a street address.
	Address string
}

// String renders the MECARD payload.
func (c Contact) String() (string, error) {
	if strings.TrimSpace(c.Name) == "" && strings.TrimSpace(c.Org) == "" &&
		strings.TrimSpace(c.Tel) == "" && strings.TrimSpace(c.Email) == "" {
		return "", fmt.Errorf("qr: contact needs at least a name, an organisation, a phone number or an email address")
	}
	var b strings.Builder
	b.WriteString("MECARD:")
	for _, f := range []struct{ key, val string }{
		{"N", c.Name},
		{"ORG", c.Org},
		{"TEL", c.Tel},
		{"EMAIL", c.Email},
		{"URL", c.URL},
		{"ADR", c.Address},
	} {
		if strings.TrimSpace(f.val) == "" {
			continue
		}
		b.WriteString(f.key + ":" + escape(f.val) + ";")
	}
	b.WriteString(";")
	return b.String(), nil
}

// SMS is a text message draft.
type SMS struct {
	// Number is the recipient's phone number.
	Number string
	// Body is the message to pre-fill.
	Body string
}

// String renders the SMSTO: payload, the form phone cameras act on.
func (s SMS) String() (string, error) {
	number, err := phone(s.Number)
	if err != nil {
		return "", err
	}
	return "SMSTO:" + number + ":" + strings.TrimSpace(s.Body), nil
}

// Email is a mail draft.
type Email struct {
	// To is the recipient address.
	To string
	// Subject is the pre-filled subject.
	Subject string
	// Body is the pre-filled message.
	Body string
}

// String renders a mailto: link, URL-encoding the subject and body.
func (e Email) String() (string, error) {
	to := strings.TrimSpace(e.To)
	if to == "" || !strings.Contains(to, "@") {
		return "", fmt.Errorf("qr: email address %q is not valid", e.To)
	}
	payload := "mailto:" + to
	var q []string
	if s := strings.TrimSpace(e.Subject); s != "" {
		q = append(q, "subject="+url.QueryEscape(s))
	}
	if s := strings.TrimSpace(e.Body); s != "" {
		q = append(q, "body="+url.QueryEscape(s))
	}
	if len(q) > 0 {
		payload += "?" + strings.Join(q, "&")
	}
	return payload, nil
}

// Geo is a map pin.
type Geo struct {
	// Latitude and Longitude are decimal degrees.
	Latitude  float64
	Longitude float64
	// Label is an optional place name shown by the scanner.
	Label string
}

// String renders a geo: payload. The label rides in the ?q= query, which is
// what map apps read; the bare coordinate form is still valid without it.
func (g Geo) String() (string, error) {
	if g.Latitude < -90 || g.Latitude > 90 {
		return "", fmt.Errorf("qr: latitude %v is outside -90..90", g.Latitude)
	}
	if g.Longitude < -180 || g.Longitude > 180 {
		return "", fmt.Errorf("qr: longitude %v is outside -180..180", g.Longitude)
	}
	lat := strconv.FormatFloat(g.Latitude, 'f', -1, 64)
	lon := strconv.FormatFloat(g.Longitude, 'f', -1, 64)
	payload := "geo:" + lat + "," + lon
	if label := strings.TrimSpace(g.Label); label != "" {
		payload += "?q=" + lat + "," + lon + "(" + label + ")"
	}
	return payload, nil
}

// telPayload renders a dialler link, dropping the spaces and dashes people
// write phone numbers with.
func telPayload(s string) (string, error) {
	number, err := phone(s)
	if err != nil {
		return "", err
	}
	return "tel:" + number, nil
}

// phone normalises a phone number to digits and a leading +.
func phone(s string) (string, error) {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '+' && b.Len() == 0:
			b.WriteRune(r)
		case r == ' ', r == '-', r == '(', r == ')', r == '.':
		default:
			return "", fmt.Errorf("qr: phone number %q contains %q", s, r)
		}
	}
	out := b.String()
	if strings.TrimLeft(out, "+") == "" {
		return "", fmt.Errorf("qr: phone number %q has no digits", s)
	}
	return out, nil
}
