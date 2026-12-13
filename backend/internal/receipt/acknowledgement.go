// Package receipt checks the acknowledgements returned to customer-side senders.
package receipt

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
)

func readCounts(body []byte, numberKey string) (value int64, replayed *bool, ok bool) {
	d := json.NewDecoder(bytes.NewReader(body))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return 0, nil, false
	}
	var number *int64
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return 0, nil, false
		}
		switch key {
		case numberKey:
			if number != nil || d.Decode(&number) != nil || number == nil || *number < 0 {
				return 0, nil, false
			}
		case "replayed":
			if replayed != nil || d.Decode(&replayed) != nil || replayed == nil {
				return 0, nil, false
			}
		default:
			return 0, nil, false
		}
	}
	if token, err := d.Token(); err != nil || token != json.Delim('}') || number == nil {
		return 0, nil, false
	}
	_, err := d.Token()
	return *number, replayed, err == io.EOF
}

// The independent AI source endpoint always returns an ID and a replay flag.
func ValidSource(body []byte) bool {
	id, replayed, ok := readCounts(body, "id")
	return ok && id > 0 && replayed != nil
}

// The runtime endpoint returns the batch count, including on a replay. A
// successful HTTP status alone can come from an unrelated proxy or login page.
func ConfirmsRuntimeBatch(response *http.Response, expected int) bool {
	if response.StatusCode != http.StatusOK {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return false
	}
	const limit = 1024
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || len(body) > limit {
		return false
	}
	accepted, _, ok := readCounts(body, "accepted")
	return ok && accepted == int64(expected)
}
