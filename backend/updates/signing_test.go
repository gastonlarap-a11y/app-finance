package updates

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/updater"
)

const (
	feedRepo = "owner/repo"
	// assetURL is the artifact's public download URL; its signature is at + ".sig".
	assetURL = "https://github.com/owner/repo/releases/download/v0.4.0/app-finance-darwin-universal.zip"
	// apiAssetURL is what Wails v3.1.0's GitHub provider stores as
	// "github.asset.url": the API URL, which has no ".sig" sibling.
	apiAssetURL = "https://api.github.com/repos/owner/repo/releases/assets/123"
)

// fakeFeed stands in for Wails' GitHub provider.
type fakeFeed struct {
	rel *updater.Release
	err error
}

func (f *fakeFeed) Name() string { return "github" }
func (f *fakeFeed) Check(context.Context, updater.CheckRequest) (*updater.Release, error) {
	return f.rel, f.err
}
func (f *fakeFeed) Download(context.Context, *updater.Release, io.Writer, func(int64, int64)) error {
	return nil
}

// roundTrip answers every request in memory (the sandbox cannot bind ports).
type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func respond(status int, body string) roundTrip {
	return func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	}
}

// fromFeed is a release as Wails' GitHub provider returns it: digest from
// SHA256SUMS.txt, no signature, the tag and the API asset URL in Metadata.
func fromFeed() *updater.Release {
	rel := verified("0.4.0")
	rel.Verification.Signature, rel.Verification.SignatureAlgo = nil, ""
	rel.Metadata = map[string]any{releaseTagKey: "v0.4.0", "github.asset.url": apiAssetURL}
	return rel
}

func TestEmbeddedSigningKeyParses(t *testing.T) {
	pub, err := parseSigningKey(signingPublicKeyPEM)
	if err != nil {
		t.Fatalf("update_signing.pub: %v", err)
	}
	if len(pub) != ed25519.PublicKeySize {
		t.Fatalf("key size = %d", len(pub))
	}
	if _, err := parseSigningKey([]byte("not a key")); err == nil {
		t.Fatal("parsed garbage as a key")
	}
}

func TestSignedProviderAttachesTheSignature(t *testing.T) {
	sig := ed25519.Sign(testKey, fromFeed().Verification.Digest)
	var fetched string
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		fetched = r.URL.String()
		return respond(http.StatusOK, base64.StdEncoding.EncodeToString(sig)+"\n")(r)
	})}
	p := newSignedProvider(&fakeFeed{rel: fromFeed()}, feedRepo, client)

	rel, err := p.Check(t.Context(), updater.CheckRequest{})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	// Never derived from the API URL in "github.asset.url" (Wails ≥ v3.1.0).
	if fetched != assetURL+".sig" {
		t.Fatalf("fetched %q, want the public artifact URL + .sig", fetched)
	}
	if rel.Verification.SignatureAlgo != sigAlgo || !ed25519.Verify(testKey.Public().(ed25519.PublicKey), rel.Verification.Digest, rel.Verification.Signature) {
		t.Fatalf("verification = %+v, want the fetched ed25519 signature", rel.Verification)
	}
	if problem := signatureProblem(rel, testKey.Public().(ed25519.PublicKey)); problem != "" {
		t.Fatalf("a correctly signed release was refused: %s", problem)
	}
}

func TestSignedProviderEdgeCases(t *testing.T) {
	noFetch := roundTrip(func(r *http.Request) (*http.Response, error) {
		t.Errorf("unexpected request to %s", r.URL)
		return nil, errors.New("no network in this case")
	})
	tests := []struct {
		name      string
		feed      *fakeFeed
		transport http.RoundTripper
		wantErr   bool
		unsigned  bool // the release comes back without a signature (Service refuses it)
	}{
		{name: "up to date", feed: &fakeFeed{}, transport: noFetch},
		{name: "feed error", feed: &fakeFeed{err: errors.New("offline")}, transport: noFetch, wantErr: true},
		{name: "no checksum: nothing to sign", feed: &fakeFeed{rel: func() *updater.Release {
			rel := fromFeed()
			rel.Verification = nil
			return rel
		}()}, transport: noFetch},
		{name: "no .sig asset", feed: &fakeFeed{rel: fromFeed()}, transport: respond(http.StatusNotFound, "Not Found"), unsigned: true},
		{name: "server error", feed: &fakeFeed{rel: fromFeed()}, transport: respond(http.StatusBadGateway, ""), wantErr: true},
		{name: "malformed signature", feed: &fakeFeed{rel: fromFeed()}, transport: respond(http.StatusOK, "<html>"), wantErr: true},
		{name: "truncated signature", feed: &fakeFeed{rel: fromFeed()}, transport: respond(http.StatusOK, base64.StdEncoding.EncodeToString([]byte("short"))), wantErr: true},
		{name: "no release tag", feed: &fakeFeed{rel: func() *updater.Release {
			rel := fromFeed()
			delete(rel.Metadata, releaseTagKey)
			return rel
		}()}, transport: noFetch, wantErr: true},
		{name: "no artifact name", feed: &fakeFeed{rel: func() *updater.Release {
			rel := fromFeed()
			rel.Artifact.Filename = ""
			return rel
		}()}, transport: noFetch, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newSignedProvider(tt.feed, feedRepo, &http.Client{Transport: tt.transport})
			rel, err := p.Check(t.Context(), updater.CheckRequest{})
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.unsigned {
				if rel == nil || len(rel.Verification.Signature) != 0 {
					t.Fatalf("release = %+v, want it back unsigned", rel)
				}
				if problem := signatureProblem(rel, testKey.Public().(ed25519.PublicKey)); !strings.Contains(problem, "no está firmada") {
					t.Fatalf("unsigned release problem = %q", problem)
				}
			}
		})
	}
}

func TestSignatureURLEscapesPathSegments(t *testing.T) {
	p := newSignedProvider(&fakeFeed{}, feedRepo, nil)
	tests := []struct {
		name, tag, file, want string
	}{
		{name: "plain", tag: "v0.4.0", file: "app.zip",
			want: "https://github.com/owner/repo/releases/download/v0.4.0/app.zip.sig"},
		{name: "a tag cannot climb the path", tag: "v1/../../evil", file: "app.zip",
			want: "https://github.com/owner/repo/releases/download/v1%2F..%2F..%2Fevil/app.zip.sig"},
		{name: "spaces in the artifact", tag: "v1", file: "App Finance.zip",
			want: "https://github.com/owner/repo/releases/download/v1/App%20Finance.zip.sig"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rel := &updater.Release{Artifact: updater.Artifact{Filename: tt.file}, Metadata: map[string]any{releaseTagKey: tt.tag}}
			got, err := p.signatureURL(rel)
			if err != nil {
				t.Fatalf("signatureURL: %v", err)
			}
			if got != tt.want {
				t.Fatalf("signatureURL = %q, want %q", got, tt.want)
			}
		})
	}
}
