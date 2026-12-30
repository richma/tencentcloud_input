package aliyun

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Credentials holds Alibaba Cloud RAM / STS authentication material.
type Credentials struct {
	AccessKeyID     string
	AccessKeySecret string
	SecurityToken   string
}

// SignParams configures an Alibaba Cloud OpenAPI RPC v1 (HMAC-SHA1) signed POST request.
type SignParams struct {
	Method    string
	Action    string
	Version   string
	Params    map[string]string
	Creds     Credentials
	Timestamp time.Time
	Nonce     string
}

// BuildSignedForm computes the Alibaba Cloud RPC SignatureVersion=1.0 (HMAC-SHA1)
// signature and returns the URL-encoded POST form payload.
func BuildSignedForm(p SignParams) (string, error) {
	if p.Creds.AccessKeyID == "" || p.Creds.AccessKeySecret == "" {
		return "", fmt.Errorf("aliyun: access_key_id and access_key_secret are required")
	}
	if p.Action == "" || p.Version == "" {
		return "", fmt.Errorf("aliyun: action and version are required")
	}
	method := strings.ToUpper(strings.TrimSpace(p.Method))
	if method == "" {
		method = "POST"
	}
	ts := p.Timestamp.UTC()
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	nonce := p.Nonce
	if nonce == "" {
		nonce = randomNonce()
	}

	all := make(map[string]string, len(p.Params)+10)
	for k, v := range p.Params {
		all[k] = v
	}
	all["Format"] = "JSON"
	all["Version"] = p.Version
	all["AccessKeyId"] = p.Creds.AccessKeyID
	all["SignatureMethod"] = "HMAC-SHA1"
	all["Timestamp"] = ts.Format("2006-01-02T15:04:05Z")
	all["SignatureVersion"] = "1.0"
	all["SignatureNonce"] = nonce
	all["Action"] = p.Action
	if p.Creds.SecurityToken != "" {
		all["SecurityToken"] = p.Creds.SecurityToken
	}

	keys := make([]string, 0, len(all))
	for k := range all {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var canonical strings.Builder
	for i, k := range keys {
		if i > 0 {
			canonical.WriteByte('&')
		}
		canonical.WriteString(percentEncode(k))
		canonical.WriteByte('=')
		canonical.WriteString(percentEncode(all[k]))
	}

	stringToSign := method + "&" + percentEncode("/") + "&" + percentEncode(canonical.String())
	mac := hmac.New(sha1.New, []byte(p.Creds.AccessKeySecret+"&"))
	_, _ = mac.Write([]byte(stringToSign))
	sig := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	return canonical.String() + "&Signature=" + percentEncode(sig), nil
}

// percentEncode follows Alibaba Cloud RPC RFC 3986 encoding rules.
func percentEncode(s string) string {
	encoded := url.QueryEscape(s)
	encoded = strings.ReplaceAll(encoded, "+", "%20")
	encoded = strings.ReplaceAll(encoded, "*", "%2A")
	encoded = strings.ReplaceAll(encoded, "%7E", "~")
	return encoded
}

func randomNonce() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
