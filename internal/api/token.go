package api

import (
	"hash/crc32"
	"strings"
)

// TokenPrefix starts every token of XVer.
const TokenPrefix = "xver_pat_"

const (
	tokenAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	secretLength  = 32
	checkLength   = 6
	tokenLength   = len(TokenPrefix) + secretLength + checkLength
)

// ValidToken reports whether s has the form of a token and its checksum matches. It catches a
// mistyped or cut token before it is sent; it says nothing about whether the token works.
func ValidToken(s string) bool {
	if len(s) != tokenLength || !strings.HasPrefix(s, TokenPrefix) {
		return false
	}
	for i := len(TokenPrefix); i < tokenLength; i++ {
		if strings.IndexByte(tokenAlphabet, s[i]) < 0 {
			return false
		}
	}
	body := s[:tokenLength-checkLength]
	return s[tokenLength-checkLength:] == checksum(body)
}

func checksum(body string) string {
	out := []byte(strings.Repeat("0", checkLength))
	for n, i := crc32.ChecksumIEEE([]byte(body)), checkLength-1; n > 0 && i >= 0; i-- {
		out[i] = tokenAlphabet[n%62]
		n /= 62
	}
	return string(out)
}

// DisplayPrefix is the part of a token that may be shown, as the console shows it.
func DisplayPrefix(token string) string {
	if len(token) < len(TokenPrefix)+4 {
		return TokenPrefix
	}
	return token[:len(TokenPrefix)+4]
}
