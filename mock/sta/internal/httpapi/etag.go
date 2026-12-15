package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
)

func etag(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:16])
}
