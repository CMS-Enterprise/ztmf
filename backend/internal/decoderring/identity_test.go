package decoderring

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

// The token is what decoder ring's verifier accepts: a short-lived presigned
// GetCallerIdentity call to STS, signed over the audience.
func TestPresignIdentity(t *testing.T) {
	client := sts.NewPresignClient(sts.New(sts.Options{
		Region:      "us-east-1",
		Credentials: credentials.NewStaticCredentialsProvider("AKIDEXAMPLE", "secret", "session"),
	}))
	token, err := presignIdentity(client)(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(token)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Scheme != "https" || u.Host != "sts.us-east-1.amazonaws.com" || u.Path != "/" {
		t.Errorf("URL = %s", token)
	}
	for k, want := range map[string]string{"Action": "GetCallerIdentity", "Version": "2011-06-15", "X-Amz-Expires": "60"} {
		if q.Get(k) != want {
			t.Errorf("%s = %q, want %q", k, q.Get(k), want)
		}
	}
	if !strings.Contains(q.Get("X-Amz-SignedHeaders"), strings.ToLower(audienceHeader)) {
		t.Errorf("SignedHeaders = %q, want the audience signed", q.Get("X-Amz-SignedHeaders"))
	}
}
