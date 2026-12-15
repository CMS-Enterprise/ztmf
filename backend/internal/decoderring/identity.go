package decoderring

import (
	"context"
	"sync"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

// IdentityHeader carries ZTMF's identity on mappings reads: a presigned STS
// GetCallerIdentity URL, which decoder ring has STS check and accepts only for
// ZTMF's API task role.
const IdentityHeader = "X-Decoder-Ring-Identity"

// The audience is signed into the URL, so a token made for decoder ring is
// refused by any other service that checks identity the same way, and the
// reverse.
const (
	audienceHeader = "X-Decoder-Ring-Audience"
	audience       = "zt-decoder-ring"
)

// Identity returns a fresh identity token for one request.
type Identity func(ctx context.Context) (string, error)

// AWSIdentity signs with the API task role's credentials from the default AWS
// config. It's loaded on first use and again after a failed load, so missing
// credentials turn the controls off until they're fixed, never stop the API.
func AWSIdentity() Identity {
	var (
		mu      sync.Mutex
		presign Identity
	)
	return func(ctx context.Context) (string, error) {
		mu.Lock()
		if presign == nil {
			cfg, err := config.LoadDefaultConfig(ctx)
			if err != nil {
				mu.Unlock()
				return "", err
			}
			presign = presignIdentity(sts.NewPresignClient(sts.NewFromConfig(cfg)))
		}
		p := presign
		mu.Unlock()
		return p(ctx)
	}
}

// presignIdentity presigns GetCallerIdentity for 60 seconds, over the audience header.
func presignIdentity(client *sts.PresignClient) Identity {
	withAudience := func(o *sts.PresignOptions) {
		o.ClientOptions = append(o.ClientOptions, func(o *sts.Options) {
			o.APIOptions = append(o.APIOptions,
				smithyhttp.AddHeaderValue(audienceHeader, audience),
				smithyhttp.AddHeaderValue("X-Amz-Expires", "60"))
		})
	}
	return func(ctx context.Context) (string, error) {
		req, err := client.PresignGetCallerIdentity(ctx, &sts.GetCallerIdentityInput{}, withAudience)
		if err != nil {
			return "", err
		}
		return req.URL, nil
	}
}
