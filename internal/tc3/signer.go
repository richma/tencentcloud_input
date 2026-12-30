package tc3

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	algorithm       = "TC3-HMAC-SHA256"
	contentTypeJSON = "application/json; charset=utf-8"
	signedHeaders   = "content-type;host;x-tc-action"
	requestClient   = "categraf-input-tencentcloud"
)

// Credentials holds Tencent Cloud API authentication material.
// Token is optional and required only for STS temporary credentials (e.g. CVM CAM roles).
type Credentials struct {
	SecretID  string
	SecretKey string
	Token     string
}

// SignParams encapsulates all fields required to compute a TC3-HMAC-SHA256 signature.
type SignParams struct {
	Service   string
	Host      string
	Action    string
	Version   string
	Region    string
	Payload   []byte
	Timestamp time.Time
	Creds     Credentials
}

// SignRequest computes the TC3-HMAC-SHA256 Authorization header and returns all
// standard Tencent Cloud API v3 headers for a POST JSON request.
func SignRequest(p SignParams) (http.Header, error) {
	if p.Creds.SecretID == "" || p.Creds.SecretKey == "" {
		return nil, fmt.Errorf("tc3: secret_id and secret_key are required")
	}
	if p.Service == "" || p.Host == "" || p.Action == "" || p.Version == "" {
		return nil, fmt.Errorf("tc3: service, host, action, and version are required")
	}

	ts := p.Timestamp.UTC()
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	unixTS := ts.Unix()
	date := ts.Format("2006-01-02")

	hostLower := strings.ToLower(strings.TrimSpace(p.Host))
	actionLower := strings.ToLower(strings.TrimSpace(p.Action))

	// Step 1: Canonical request
	hashedPayload := sha256Hex(p.Payload)
	canonicalHeaders := fmt.Sprintf(
		"content-type:%s\nhost:%s\nx-tc-action:%s\n",
		contentTypeJSON,
		hostLower,
		actionLower,
	)
	canonicalRequest := strings.Join([]string{
		http.MethodPost,
		"/",
		"",
		canonicalHeaders,
		signedHeaders,
		hashedPayload,
	}, "\n")

	// Step 2: String to sign
	credentialScope := fmt.Sprintf("%s/%s/tc3_request", date, p.Service)
	stringToSign := strings.Join([]string{
		algorithm,
		strconv.FormatInt(unixTS, 10),
		credentialScope,
		sha256Hex([]byte(canonicalRequest)),
	}, "\n")

	// Step 3: Derive signing key and compute signature
	secretDate := hmacSHA256([]byte("TC3"+p.Creds.SecretKey), date)
	secretService := hmacSHA256(secretDate, p.Service)
	secretSigning := hmacSHA256(secretService, "tc3_request")
	signature := hex.EncodeToString(hmacSHA256(secretSigning, stringToSign))

	// Step 4: Authorization header
	authorization := fmt.Sprintf(
		"%s Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		algorithm,
		p.Creds.SecretID,
		credentialScope,
		signedHeaders,
		signature,
	)

	headers := make(http.Header, 8)
	headers.Set("Authorization", authorization)
	headers.Set("Content-Type", contentTypeJSON)
	headers.Set("Host", p.Host)
	headers.Set("X-TC-Action", p.Action)
	headers.Set("X-TC-Timestamp", strconv.FormatInt(unixTS, 10))
	headers.Set("X-TC-Version", p.Version)
	headers.Set("X-TC-RequestClient", requestClient)
	if p.Region != "" {
		headers.Set("X-TC-Region", p.Region)
	}
	if p.Creds.Token != "" {
		headers.Set("X-TC-Token", p.Creds.Token)
	}

	return headers, nil
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, msg string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(msg))
	return mac.Sum(nil)
}
