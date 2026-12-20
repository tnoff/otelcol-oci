// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ociobjectstorageexporter

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/stretchr/testify/require"
)

// object is what the fake Object Storage keeps of an upload.
type object struct {
	bucket      string
	key         string
	body        []byte
	contentType string
	tier        string
}

// fakeObjectStorage serves the two calls the exporter makes: GetNamespace and PutObject. status, when set,
// answers every PutObject with that code instead of storing it.
type fakeObjectStorage struct {
	*httptest.Server

	mu         sync.Mutex
	namespace  string
	status     int
	objects    []object
	putCalls   int
	namespaces int
}

func newFakeObjectStorage(t *testing.T, namespace string) *fakeObjectStorage {
	t.Helper()
	f := &fakeObjectStorage{namespace: namespace}
	f.Server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeObjectStorage) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	switch {
	case r.Method == http.MethodGet && (r.URL.Path == "/n" || r.URL.Path == "/n/"):
		f.namespaces++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`"` + f.namespace + `"`))
	case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/n/"):
		f.putCalls++
		body, _ := io.ReadAll(r.Body)
		if f.status != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(f.status)
			_, _ = w.Write([]byte(`{"code":"Failure","message":"refused by the fake"}`))
			return
		}
		// /n/<namespace>/b/<bucket>/o/<key...>
		parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/n/"), "/", 4)
		if len(parts) != 4 || parts[1] != "b" {
			http.Error(w, "bad path", http.StatusBadRequest)
			return
		}
		rest := strings.SplitN(parts[2]+"/"+parts[3], "/o/", 2)
		f.objects = append(f.objects, object{
			bucket:      rest[0],
			key:         rest[1],
			body:        body,
			contentType: r.Header.Get("Content-Type"),
			tier:        r.Header.Get("storage-tier"),
		})
		w.Header().Set("Etag", "fake")
		w.WriteHeader(http.StatusOK)
	default:
		http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, http.StatusNotImplemented)
	}
}

func (f *fakeObjectStorage) stored() []object {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]object(nil), f.objects...)
}

func (f *fakeObjectStorage) setStatus(code int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = code
}

func (f *fakeObjectStorage) puts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.putCalls
}

// testProvider signs with a key made for the test, so no key material is kept in the repository.
func testProvider(t *testing.T) common.ConfigurationProvider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return common.NewRawConfigurationProvider(
		"ocid1.tenancy.oc1..test", "ocid1.user.oc1..test", "us-sanjose-1",
		"00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00", string(pemKey), nil)
}
