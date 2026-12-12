package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/cloud"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/radix29/pgms/internal/config"
)

// DeviceCodePrompt is the provider's UI-only device-code instruction.
type DeviceCodePrompt struct {
	URL, Code string
}

type entraBrowserFactory func(*azidentity.InteractiveBrowserCredentialOptions) (azcore.TokenCredential, error)
type entraDeviceFactory func(*azidentity.DeviceCodeCredentialOptions) (azcore.TokenCredential, error)

// AcquireEntra makes one explicit sign-in request. The credential itself is not
// retained; pools and sessions can use only the returned single-use token.
// Device Code requires prompt to enqueue its UI update and return without waiting
// for user input, so the SDK can begin polling.
func AcquireEntra(ctx context.Context, cfg *EntraConfig, prompt func(DeviceCodePrompt)) (*EntraToken, error) {
	return acquireEntra(ctx, cfg, prompt, func(opts *azidentity.InteractiveBrowserCredentialOptions) (azcore.TokenCredential, error) {
		return azidentity.NewInteractiveBrowserCredential(opts)
	})
}

func acquireEntra(ctx context.Context, cfg *EntraConfig, prompt func(DeviceCodePrompt), browser entraBrowserFactory) (*EntraToken, error) {
	return acquireEntraWithDevice(ctx, cfg, prompt, browser, func(opts *azidentity.DeviceCodeCredentialOptions) (azcore.TokenCredential, error) {
		return azidentity.NewDeviceCodeCredential(opts)
	})
}

func acquireEntraWithDevice(ctx context.Context, cfg *EntraConfig, prompt func(DeviceCodePrompt), browser entraBrowserFactory, device entraDeviceFactory) (*EntraToken, error) {
	if cfg == nil || cfg.pool == nil {
		return nil, errors.New("validate Entra connection settings before signing in")
	}
	if err := entraEnvironmentError(os.Environ()); err != nil {
		return nil, err
	}
	if cfg.connection.AuthMethod != config.AuthEntraMFA && cfg.connection.AuthMethod != config.AuthEntraDeviceCode {
		return nil, errors.New("select an Entra authentication method")
	}
	if cfg.connection.AuthMethod == config.AuthEntraDeviceCode && prompt == nil {
		return nil, errors.New("device code sign-in requires an in-app prompt callback")
	}
	signIn, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if err := signIn.Err(); err != nil {
		return nil, entraAcquisitionError(signIn, err)
	}
	// Blank IDs intentionally select the SDK's documented developer defaults.
	var credential azcore.TokenCredential
	var err error
	if cfg.connection.AuthMethod == config.AuthEntraMFA {
		credential, err = browser(&azidentity.InteractiveBrowserCredentialOptions{
			ClientOptions: azcore.ClientOptions{Cloud: cloud.AzurePublic},
			TenantID:      cfg.tenantID,
			ClientID:      cfg.clientID,
		})
	} else {
		credential, err = device(&azidentity.DeviceCodeCredentialOptions{
			ClientOptions: azcore.ClientOptions{Cloud: cloud.AzurePublic},
			TenantID:      cfg.tenantID,
			ClientID:      cfg.clientID,
			UserPrompt: func(ctx context.Context, message azidentity.DeviceCodeMessage) error {
				if err := signIn.Err(); err != nil {
					return err
				}
				if err := ctx.Err(); err != nil {
					return err
				}
				prompt(DeviceCodePrompt{URL: message.VerificationURL, Code: message.UserCode})
				return signIn.Err()
			},
		})
	}
	if err != nil {
		return nil, entraAcquisitionError(signIn, err)
	}
	token, err := credential.GetToken(signIn, policy.TokenRequestOptions{Scopes: []string{cfg.scope}})
	if signIn.Err() != nil {
		return nil, entraAcquisitionError(signIn, signIn.Err())
	}
	if err != nil {
		// MSAL caps device polling at the code's expiry, but azidentity wraps
		// that deadline in an AuthenticationFailedError without Unwrap.
		var auth *azidentity.AuthenticationFailedError
		if cfg.connection.AuthMethod == config.AuthEntraDeviceCode &&
			(errors.Is(err, context.DeadlineExceeded) ||
				errors.As(err, &auth) && auth.RawResponse == nil && strings.HasSuffix(auth.Error(), context.DeadlineExceeded.Error())) {
			return nil, fmt.Errorf("device sign-in ended at the provider deadline; try Connect again: %w", context.DeadlineExceeded)
		}
		return nil, entraAcquisitionError(signIn, err)
	}
	if token.Token == "" || time.Until(token.ExpiresOn) < time.Minute {
		return nil, errors.New("sign-in returned no usable token or insufficient validity; try Connect again")
	}
	return &EntraToken{value: token.Token, expires: token.ExpiresOn, config: cfg}, nil
}

var entraProviderCode = regexp.MustCompile(`\bAADSTS([0-9]{4,9})\b`)

var entraProviderReasons = map[string]string{
	"access_denied":            "access denied by the identity provider",
	"authorization_declined":   "sign-in declined",
	"expired_token":            "the sign-in code expired",
	"invalid_client":           "the application registration was rejected",
	"unauthorized_client":      "the application is not authorized for this sign-in method",
	"invalid_scope":            "the requested token scope was rejected",
	"invalid_grant":            "the identity provider rejected this sign-in",
	"interaction_required":     "additional user interaction is required",
	"consent_required":         "application consent is required",
	"temporarily_unavailable":  "the identity provider is temporarily unavailable",
	"server_error":             "the identity provider could not complete sign-in",
	"authentication_canceled":  "sign-in was canceled",
	"authentication_cancelled": "sign-in was canceled",
}

// SDK AuthenticationFailedError.Error can dump the entire HTTP response. Read
// only structured provider codes and render our own text, never the description.
func entraAcquisitionError(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("sign-in timed out; try Connect again: %w", context.DeadlineExceeded)
	}
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
		return fmt.Errorf("sign-in canceled; try Connect again: %w", context.Canceled)
	}
	var response struct {
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
		ErrorCodes       []int  `json:"error_codes"`
	}
	var auth *azidentity.AuthenticationFailedError
	if errors.As(err, &auth) && auth.RawResponse != nil {
		if auth.RawResponse.Body != nil {
			_ = json.NewDecoder(io.LimitReader(auth.RawResponse.Body, 16<<10)).Decode(&response)
		}
	} else {
		// Non-HTTP SDK errors can include transport/browser details. Extract
		// only a numeric provider code; do not forward their free-form text.
		response.ErrorDescription = err.Error()
	}
	reason := "the selected sign-in method could not be completed"
	if safe, ok := entraProviderReasons[response.Error]; ok {
		reason = safe
	}
	code := ""
	if matches := entraProviderCode.FindStringSubmatch(response.ErrorDescription); len(matches) == 2 {
		code = matches[1]
	} else if len(response.ErrorCodes) > 0 && response.ErrorCodes[0] >= 1000 && response.ErrorCodes[0] <= 999999999 {
		code = strconv.Itoa(response.ErrorCodes[0])
	}
	if code != "" {
		reason += " (AADSTS" + code + ")"
	}
	return errors.New("sign-in failed: " + strings.TrimSpace(reason) + "; try Connect again")
}
