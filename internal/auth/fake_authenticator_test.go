package auth

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
	"github.com/go-webauthn/webauthn/protocol/webauthncose"
	"github.com/stretchr/testify/require"
)

const (
	flagUserPresent  = 0x01
	flagAttestedData = 0x40
)

// fakeAuthenticator is a software passkey together with the browser that drives it. It
// signs with a real key, so responses go through the WebAuthn library's own checks.
type fakeAuthenticator struct {
	origin     string
	rpID       string
	credID     []byte
	userHandle []byte
	key        *ecdsa.PrivateKey
	signCount  uint32
}

func testAuthenticator(tb testing.TB, credID string) *fakeAuthenticator {
	tb.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(tb, err)
	return &fakeAuthenticator{
		origin: testOrigin,
		rpID:   "localhost",
		credID: []byte(credID),
		key:    key,
	}
}

// create answers a registration challenge as navigator.credentials.create would.
func (a *fakeAuthenticator) create(tb testing.TB, options *protocol.CredentialCreation) *http.Request {
	tb.Helper()
	handle, ok := options.Response.User.ID.(protocol.URLEncodedBase64)
	require.True(tb, ok)
	a.userHandle = handle

	point, err := a.key.PublicKey.Bytes() // 0x04 || X || Y
	require.NoError(tb, err)
	publicKey, err := webauthncbor.Marshal(webauthncose.EC2PublicKeyData{
		PublicKeyData: webauthncose.PublicKeyData{
			KeyType:   int64(webauthncose.EllipticKey),
			Algorithm: int64(webauthncose.AlgES256),
		},
		Curve:  int64(webauthncose.P256),
		XCoord: point[1:33],
		YCoord: point[33:],
	})
	require.NoError(tb, err)

	authData := a.authenticatorData(flagUserPresent | flagAttestedData)
	authData = append(authData, make([]byte, 16)...) // AAGUID
	authData = binary.BigEndian.AppendUint16(authData, uint16(len(a.credID)))
	authData = append(authData, a.credID...)
	authData = append(authData, publicKey...)
	attestation, err := webauthncbor.Marshal(map[string]any{
		"fmt":      "none",
		"attStmt":  map[string]any{},
		"authData": authData,
	})
	require.NoError(tb, err)

	return a.request(tb, map[string]string{
		"clientDataJSON":    encode(a.clientData(tb, "webauthn.create", options.Response.Challenge)),
		"attestationObject": encode(attestation),
	})
}

// get answers a login challenge as navigator.credentials.get would.
func (a *fakeAuthenticator) get(tb testing.TB, options *protocol.CredentialAssertion) *http.Request {
	tb.Helper()
	a.signCount++
	authData := a.authenticatorData(flagUserPresent)
	clientData := a.clientData(tb, "webauthn.get", options.Response.Challenge)
	clientHash := sha256.Sum256(clientData)
	digest := sha256.Sum256(append(bytes.Clone(authData), clientHash[:]...))
	signature, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	require.NoError(tb, err)

	return a.request(tb, map[string]string{
		"clientDataJSON":    encode(clientData),
		"authenticatorData": encode(authData),
		"signature":         encode(signature),
		"userHandle":        encode(a.userHandle),
	})
}

func (a *fakeAuthenticator) authenticatorData(flags byte) []byte {
	rpHash := sha256.Sum256([]byte(a.rpID))
	return binary.BigEndian.AppendUint32(append(rpHash[:], flags), a.signCount)
}

func (a *fakeAuthenticator) clientData(tb testing.TB, ceremony string, challenge protocol.URLEncodedBase64) []byte {
	tb.Helper()
	data, err := json.Marshal(map[string]any{
		"type":      ceremony,
		"challenge": encode(challenge),
		"origin":    a.origin,
	})
	require.NoError(tb, err)
	return data
}

func (a *fakeAuthenticator) request(tb testing.TB, response map[string]string) *http.Request {
	tb.Helper()
	body, err := json.Marshal(map[string]any{
		"id":       encode(a.credID),
		"rawId":    encode(a.credID),
		"type":     "public-key",
		"response": response,
	})
	require.NoError(tb, err)
	return httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
}

func encode(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
