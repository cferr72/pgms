package db

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/cloud"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/radix29/pgms/internal/config"
)

type entraTestCredential func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error)

func (f entraTestCredential) GetToken(ctx context.Context, opts policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return f(ctx, opts)
}

func TestAcquireEntraOneExplicitBrowserRequest(t *testing.T) {
	draft := entraTestDraft(t)
	t.Setenv("AZURE_AUTHORITY_HOST", "https://nonfunctional-ignored.example")
	for _, fabric := range []bool{false, true} {
		if fabric {
			draft.Connection.Host = "example.daily.horizondb.fabric.microsoft.com"
			draft.TokenScope = "https://fabric.example/.default"
		}
		cfg, err := ValidateEntra(draft)
		if err != nil {
			t.Fatal(err)
		}
		constructions, calls := 0, 0
		factory := func(opts *azidentity.InteractiveBrowserCredentialOptions) (azcore.TokenCredential, error) {
			constructions++
			if opts.TenantID != draft.TenantID || opts.ClientID != draft.ClientID ||
				opts.Cloud.ActiveDirectoryAuthorityHost != cloud.AzurePublic.ActiveDirectoryAuthorityHost ||
				opts.LoginHint != "" || len(opts.AdditionallyAllowedTenants) != 0 ||
				!reflect.ValueOf(opts.Cache).IsZero() || !reflect.ValueOf(opts.AuthenticationRecord).IsZero() ||
				opts.Logging.IncludeBody {
				t.Fatal("browser options are not explicit, public-cloud and uncached")
			}
			return entraTestCredential(func(ctx context.Context, request policy.TokenRequestOptions) (azcore.AccessToken, error) {
				calls++
				if len(request.Scopes) != 1 || request.Scopes[0] != cfg.scope {
					t.Fatal("GetToken did not request exactly the selected service scope")
				}
				if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 5*time.Minute {
					t.Fatal("interactive sign-in is unbounded")
				}
				return azcore.AccessToken{Token: "nonfunctional-synthetic-credential", ExpiresOn: time.Now().Add(time.Hour)}, nil
			}), nil
		}
		token, err := acquireEntra(context.Background(), cfg, nil, factory)
		if err != nil || token == nil || constructions != 1 || calls != 1 {
			t.Fatalf("acquisition counts constructors=%d calls=%d err=%v", constructions, calls, err)
		}
		if cfg.connection.Password != "" || cfg.pool.ConnConfig.Password != "" {
			t.Fatal("acquired credential leaked into base configuration")
		}
		if strings.Contains(fmt.Sprintf("%v %+v %#v", token, token, token), "nonfunctional-synthetic-credential") {
			t.Fatal("formatting an acquired token exposed its value")
		}
	}
}

func TestAcquireEntraOptionalSDKIdentityDefaults(t *testing.T) {
	base := entraTestDraft(t)
	t.Setenv("AZURE_TENANT_ID", "ambient-tenant-must-not-be-used")
	t.Setenv("AZURE_CLIENT_ID", "ambient-client-must-not-be-used")
	t.Setenv("AZURE_AUTHORITY_HOST", "https://nonfunctional-ignored.example")
	for _, method := range []config.AuthMethod{config.AuthEntraMFA, config.AuthEntraDeviceCode} {
		for _, fabric := range []bool{false, true} {
			for _, ids := range []struct{ tenant, client string }{
				{}, {tenant: base.TenantID}, {client: base.ClientID}, {base.TenantID, base.ClientID},
			} {
				draft := base
				draft.Connection.AuthMethod = method
				draft.TenantID, draft.ClientID = ids.tenant, ids.client
				if fabric {
					draft.Connection.Host = "example.daily.horizondb.fabric.microsoft.com"
					draft.TokenScope = "https://fabric.example/.default"
				}
				cfg, err := ValidateEntra(draft)
				if err != nil {
					t.Fatal(err)
				}
				browsers, devices, requests, prompts := 0, 0, 0, 0
				requestToken := func(ctx context.Context, opts policy.TokenRequestOptions) (azcore.AccessToken, error) {
					requests++
					if len(opts.Scopes) != 1 || opts.Scopes[0] != cfg.scope || opts.TenantID != "" {
						t.Fatal("optional IDs changed the exact scope or added a token-request tenant override")
					}
					if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 5*time.Minute {
						t.Fatal("SDK default sign-in lost its bounded application deadline")
					}
					return azcore.AccessToken{Token: "nonfunctional-synthetic-credential", ExpiresOn: time.Now().Add(time.Hour)}, nil
				}
				token, err := acquireEntraWithDevice(context.Background(), cfg, func(message DeviceCodePrompt) {
					prompts++
					if message.URL != "https://microsoft.com/devicelogin" || message.Code != "TEST-CODE" {
						t.Error("device prompt did not preserve the provider's instructions")
					}
				}, func(opts *azidentity.InteractiveBrowserCredentialOptions) (azcore.TokenCredential, error) {
					browsers++
					if method != config.AuthEntraMFA || opts.TenantID != ids.tenant || opts.ClientID != ids.client ||
						opts.Cloud.ActiveDirectoryAuthorityHost != cloud.AzurePublic.ActiveDirectoryAuthorityHost ||
						opts.LoginHint != "" || opts.RedirectURL != "" || len(opts.AdditionallyAllowedTenants) != 0 ||
						!reflect.ValueOf(opts.Cache).IsZero() || !reflect.ValueOf(opts.AuthenticationRecord).IsZero() ||
						opts.Logging.IncludeBody {
						t.Fatal("browser did not retain optional SDK IDs, public authority, zero cache and no inferred user")
					}
					return entraTestCredential(requestToken), nil
				}, func(opts *azidentity.DeviceCodeCredentialOptions) (azcore.TokenCredential, error) {
					devices++
					if method != config.AuthEntraDeviceCode || opts.TenantID != ids.tenant || opts.ClientID != ids.client ||
						opts.Cloud.ActiveDirectoryAuthorityHost != cloud.AzurePublic.ActiveDirectoryAuthorityHost ||
						opts.UserPrompt == nil || len(opts.AdditionallyAllowedTenants) != 0 ||
						!reflect.ValueOf(opts.Cache).IsZero() || !reflect.ValueOf(opts.AuthenticationRecord).IsZero() ||
						opts.Logging.IncludeBody {
						t.Fatal("device sign-in did not retain optional SDK IDs, public authority and zero cache")
					}
					return entraTestCredential(func(ctx context.Context, request policy.TokenRequestOptions) (azcore.AccessToken, error) {
						if err := opts.UserPrompt(ctx, azidentity.DeviceCodeMessage{
							UserCode: "TEST-CODE", VerificationURL: "https://microsoft.com/devicelogin",
						}); err != nil {
							return azcore.AccessToken{}, err
						}
						return requestToken(ctx, request)
					}), nil
				})
				if err != nil || token == nil || requests != 1 ||
					method == config.AuthEntraMFA && (browsers != 1 || devices != 0 || prompts != 0) ||
					method == config.AuthEntraDeviceCode && (browsers != 0 || devices != 1 || prompts != 1) {
					t.Fatalf("SDK default sign-in changed method or repeated requests: browser=%d device=%d requests=%d prompts=%d err=%v",
						browsers, devices, requests, prompts, err)
				}
				if cfg.connection.User != base.Connection.User || cfg.connection.Password != "" || cfg.pool.ConnConfig.Password != "" {
					t.Fatal("SDK default sign-in changed the database user or retained a credential in base settings")
				}
			}
		}
	}
}

func TestAcquireEntraRejectsBeforeSDK(t *testing.T) {
	cfg, err := ValidateEntra(entraTestDraft(t))
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	factory := func(*azidentity.InteractiveBrowserCredentialOptions) (azcore.TokenCredential, error) {
		calls++
		return nil, errors.New("unexpected SDK call")
	}
	if _, err := AcquireEntra(context.Background(), nil, nil); err == nil {
		t.Fatal("missing validation accepted")
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := acquireEntra(canceled, cfg, nil, factory); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled acquisition accepted")
	}
	t.Setenv("PGHOST", "nonfunctional-other-host")
	if _, err := acquireEntra(context.Background(), cfg, nil, factory); err == nil {
		t.Fatal("new ambient override was not rejected before SDK creation")
	}
	if calls != 0 {
		t.Fatal("invalid/canceled acquisition invoked the SDK")
	}
}

func TestAcquireEntraDiscardsLateAndShortLivedResults(t *testing.T) {
	cfg, err := ValidateEntra(entraTestDraft(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, late := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		factory := func(*azidentity.InteractiveBrowserCredentialOptions) (azcore.TokenCredential, error) {
			return entraTestCredential(func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
				expiry := time.Now().Add(59 * time.Second)
				if late {
					cancel()
					expiry = time.Now().Add(time.Hour)
				}
				return azcore.AccessToken{Token: "nonfunctional-synthetic-credential", ExpiresOn: expiry}, nil
			}), nil
		}
		token, err := acquireEntra(ctx, cfg, nil, factory)
		cancel()
		if token != nil || err == nil || strings.Contains(err.Error(), "nonfunctional-synthetic-credential") {
			t.Fatal("late/short-lived acquisition retained or exposed a credential")
		}
	}
}

func TestEntraProviderErrorsAreReadableWithoutResponseDump(t *testing.T) {
	sensitive := "nonfunctional-sensitive-response-fixture"
	err := &azidentity.AuthenticationFailedError{RawResponse: &http.Response{
		StatusCode: 400,
		Body: io.NopCloser(strings.NewReader(`{"error":"access_denied","error_description":"AADSTS53003: ` + sensitive +
			`","access_token":"` + sensitive + `","refresh_token":"` + sensitive + `"}`)),
	}}
	safe := entraAcquisitionError(context.Background(), err).Error()
	if !strings.Contains(safe, "access denied") || !strings.Contains(safe, "AADSTS53003") ||
		strings.Contains(safe, sensitive) || strings.Contains(safe, "access_token") {
		t.Fatal("provider error lost its safe reason/code or included response contents")
	}
	for _, raw := range []error{
		errors.New(sensitive),
		&azidentity.AuthenticationFailedError{RawResponse: &http.Response{Body: io.NopCloser(strings.NewReader(sensitive))}},
	} {
		if strings.Contains(entraAcquisitionError(context.Background(), raw).Error(), sensitive) {
			t.Fatal("free-form authentication error leaked")
		}
	}
}

func TestAcquireEntraDeviceCodeRequiresPromptWithoutBrowserFallback(t *testing.T) {
	draft := entraTestDraft(t)
	draft.Connection.AuthMethod = config.AuthEntraDeviceCode
	cfg, err := ValidateEntra(draft)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	_, err = acquireEntra(context.Background(), cfg, nil, func(*azidentity.InteractiveBrowserCredentialOptions) (azcore.TokenCredential, error) {
		calls++
		return nil, nil
	})
	if err == nil || calls != 0 {
		t.Fatal("Device Code without its in-app prompt invoked an SDK credential")
	}
}

func captureEntraStdout(t *testing.T, run func()) string {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stdout
	os.Stdout = writer
	defer func() {
		os.Stdout = previous
		_ = writer.Close()
		_ = reader.Close()
	}()
	run()
	_ = writer.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestAcquireEntraDeviceCodeOneExplicitRequestAndPromptPollHandoff(t *testing.T) {
	for _, fabric := range []bool{false, true} {
		t.Run(fmt.Sprintf("fabric=%v", fabric), func(t *testing.T) {
			draft := entraTestDraft(t)
			draft.Connection.AuthMethod = config.AuthEntraDeviceCode
			if fabric {
				draft.Connection.Host = "example.daily.horizondb.fabric.microsoft.com"
				draft.TokenScope = "https://fabric.example/.default"
			}
			t.Setenv("AZURE_AUTHORITY_HOST", "https://nonfunctional-ignored.example")
			cfg, err := ValidateEntra(draft)
			if err != nil {
				t.Fatal(err)
			}
			constructions, requests, polls, browsers := 0, 0, 0, 0
			posted := make(chan DeviceCodePrompt, 1)
			var oldPrompt func(context.Context, azidentity.DeviceCodeMessage) error
			message := azidentity.DeviceCodeMessage{
				UserCode: "TEST-CODE", VerificationURL: "https://microsoft.com/devicelogin",
				Message: "nonfunctional-provider-instructions-never-printed",
			}
			var token *EntraToken
			stdout := captureEntraStdout(t, func() {
				token, err = acquireEntraWithDevice(context.Background(), cfg, func(prompt DeviceCodePrompt) {
					posted <- prompt
				}, func(*azidentity.InteractiveBrowserCredentialOptions) (azcore.TokenCredential, error) {
					browsers++
					return nil, errors.New("unexpected browser fallback")
				}, func(opts *azidentity.DeviceCodeCredentialOptions) (azcore.TokenCredential, error) {
					constructions++
					if opts.TenantID != draft.TenantID || opts.ClientID != draft.ClientID || opts.UserPrompt == nil ||
						opts.Cloud.ActiveDirectoryAuthorityHost != cloud.AzurePublic.ActiveDirectoryAuthorityHost ||
						len(opts.AdditionallyAllowedTenants) != 0 || !reflect.ValueOf(opts.Cache).IsZero() ||
						!reflect.ValueOf(opts.AuthenticationRecord).IsZero() || opts.Logging.IncludeBody {
						t.Fatal("device options are not explicit, public-cloud, uncached and in-app")
					}
					oldPrompt = opts.UserPrompt
					return entraTestCredential(func(ctx context.Context, request policy.TokenRequestOptions) (azcore.AccessToken, error) {
						requests++
						if len(request.Scopes) != 1 || request.Scopes[0] != cfg.scope {
							t.Fatal("device flow changed the service scope or requested multiple scopes")
						}
						if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 5*time.Minute {
							t.Fatal("device flow did not retain the five-minute application cap")
						}
						if err := opts.UserPrompt(ctx, message); err != nil {
							return azcore.AccessToken{}, err
						}
						// No UI consumer runs until GetToken returns. Polling must
						// nevertheless proceed after the callback posts its update.
						polls++
						return azcore.AccessToken{Token: "nonfunctional-synthetic-credential", ExpiresOn: time.Now().Add(time.Hour)}, nil
					}), nil
				})
			})
			if err != nil || token == nil || constructions != 1 || requests != 1 || polls != 1 || browsers != 0 || stdout != "" {
				t.Fatalf("device flow outcome: constructors=%d requests=%d polls=%d browsers=%d stdout=%t error=%v",
					constructions, requests, polls, browsers, stdout != "", err)
			}
			if prompt := <-posted; prompt.URL != message.VerificationURL || prompt.Code != message.UserCode {
				t.Fatal("UI did not receive exactly the provider URL and code")
			}
			if err := oldPrompt(context.Background(), message); !errors.Is(err, context.Canceled) || len(posted) != 0 {
				t.Fatal("finished acquisition accepted a late provider callback")
			}
			if cfg.connection.User != draft.Connection.User || cfg.connection.Password != "" || cfg.pool.ConnConfig.Password != "" {
				t.Fatal("device flow changed the explicit database user or leaked a token into base settings")
			}
		})
	}
}

func TestAcquireEntraDeviceCodeFailureAndCancellationHaveNoFallback(t *testing.T) {
	for _, scenario := range []struct {
		name, provider, want string
		cancel               bool
		deadline             bool
		shortToken           bool
	}{
		{name: "provider rejection", provider: "authorization_declined", want: "sign-in declined"},
		{name: "conditional access", provider: "access_denied", want: "access denied"},
		{name: "scope rejected", provider: "invalid_scope", want: "scope was rejected"},
		{name: "provider code expires", provider: "expired_token", want: "code expired"},
		{name: "earlier provider deadline", deadline: true, want: "provider deadline"},
		{name: "late canceled token", cancel: true, want: "canceled"},
		{name: "short-lived token", shortToken: true, want: "insufficient validity"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			draft := entraTestDraft(t)
			draft.Connection.AuthMethod = config.AuthEntraDeviceCode
			cfg, err := ValidateEntra(draft)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			browsers, constructions, requests, prompts := 0, 0, 0, 0
			sensitive := "nonfunctional-sensitive-response-fixture"
			var token *EntraToken
			stdout := captureEntraStdout(t, func() {
				token, err = acquireEntraWithDevice(ctx, cfg, func(DeviceCodePrompt) { prompts++ },
					func(*azidentity.InteractiveBrowserCredentialOptions) (azcore.TokenCredential, error) {
						browsers++
						return nil, errors.New("unexpected fallback")
					}, func(opts *azidentity.DeviceCodeCredentialOptions) (azcore.TokenCredential, error) {
						constructions++
						return entraTestCredential(func(request context.Context, _ policy.TokenRequestOptions) (azcore.AccessToken, error) {
							requests++
							if err := opts.UserPrompt(request, azidentity.DeviceCodeMessage{UserCode: "TEST-CODE", VerificationURL: "https://microsoft.com/devicelogin"}); err != nil {
								return azcore.AccessToken{}, err
							}
							switch {
							case scenario.cancel:
								cancel()
								return azcore.AccessToken{Token: sensitive, ExpiresOn: time.Now().Add(time.Hour)}, nil
							case scenario.deadline:
								return azcore.AccessToken{}, context.DeadlineExceeded
							case scenario.shortToken:
								return azcore.AccessToken{Token: sensitive, ExpiresOn: time.Now().Add(59 * time.Second)}, nil
							default:
								return azcore.AccessToken{}, &azidentity.AuthenticationFailedError{RawResponse: &http.Response{
									StatusCode: 400,
									Body: io.NopCloser(strings.NewReader(`{"error":"` + scenario.provider +
										`","error_description":"AADSTS53003 ` + sensitive + `","refresh_token":"` + sensitive + `"}`)),
								}}
							}
						}), nil
					})
			})
			if token != nil || err == nil || !strings.Contains(err.Error(), scenario.want) ||
				strings.Contains(err.Error(), sensitive) || strings.Contains(err.Error(), "refresh_token") ||
				browsers != 0 || constructions != 1 || requests != 1 || prompts != 1 || stdout != "" {
				t.Fatalf("device failure lost its reason, leaked output or retried: constructors=%d requests=%d browsers=%d error=%v",
					constructions, requests, browsers, err)
			}
			if scenario.deadline && !errors.Is(err, context.DeadlineExceeded) || scenario.cancel && !errors.Is(err, context.Canceled) {
				t.Fatal("device deadline/cancellation identity was lost")
			}
		})
	}
}

func TestAcquireEntraDeviceCodeRejectsCanceledOrExpiredRequestsBeforeSDK(t *testing.T) {
	draft := entraTestDraft(t)
	draft.Connection.AuthMethod = config.AuthEntraDeviceCode
	cfg, err := ValidateEntra(draft)
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stop()
	for _, ctx := range []context.Context{canceled, expired} {
		calls := 0
		_, err := acquireEntraWithDevice(ctx, cfg, func(DeviceCodePrompt) { t.Error("unexpected prompt") },
			func(*azidentity.InteractiveBrowserCredentialOptions) (azcore.TokenCredential, error) {
				calls++
				return nil, nil
			}, func(*azidentity.DeviceCodeCredentialOptions) (azcore.TokenCredential, error) {
				calls++
				return nil, nil
			})
		if !errors.Is(err, ctx.Err()) || calls != 0 {
			t.Fatal("inactive device request constructed an SDK credential")
		}
	}
}

type entraTestTransport func(*http.Request) (*http.Response, error)

func (f entraTestTransport) Do(request *http.Request) (*http.Response, error) { return f(request) }

func TestAcquireEntraDeviceCodeSDKExpiryUsesProviderDeadlineWithoutNetwork(t *testing.T) {
	draft := entraTestDraft(t)
	draft.Connection.AuthMethod = config.AuthEntraDeviceCode
	cfg, err := ValidateEntra(draft)
	if err != nil {
		t.Fatal(err)
	}
	prompts, requests := 0, 0
	browsers := 0
	var token *EntraToken
	stdout := captureEntraStdout(t, func() {
		token, err = acquireEntraWithDevice(context.Background(), cfg, func(DeviceCodePrompt) { prompts++ },
			func(*azidentity.InteractiveBrowserCredentialOptions) (azcore.TokenCredential, error) {
				browsers++
				return nil, errors.New("unexpected fallback")
			}, func(opts *azidentity.DeviceCodeCredentialOptions) (azcore.TokenCredential, error) {
				opts.DisableInstanceDiscovery = true
				opts.Transport = entraTestTransport(func(request *http.Request) (*http.Response, error) {
					body := ""
					switch {
					case strings.Contains(request.URL.Path, ".well-known/openid-configuration"):
						body = `{"authorization_endpoint":"https://login.microsoftonline.com/synthetic-tenant/oauth2/v2.0/authorize",` +
							`"token_endpoint":"https://login.microsoftonline.com/synthetic-tenant/oauth2/v2.0/token",` +
							`"issuer":"https://login.microsoftonline.com/synthetic-tenant/v2.0"}`
					case strings.HasSuffix(request.URL.Path, "/devicecode"):
						body = `{"device_code":"nonfunctional-device-code","user_code":"TEST-CODE",` +
							`"verification_uri":"https://microsoft.com/devicelogin","expires_in":0,"interval":1,"message":"never print this"}`
					default:
						t.Errorf("unexpected synthetic SDK request path %q", request.URL.Path)
						return nil, errors.New("unexpected synthetic SDK request")
					}
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}},
						Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
				})
				credential, err := azidentity.NewDeviceCodeCredential(opts)
				if err != nil {
					return nil, err
				}
				return entraTestCredential(func(ctx context.Context, opts policy.TokenRequestOptions) (azcore.AccessToken, error) {
					requests++
					return credential.GetToken(ctx, opts)
				}), nil
			})
	})
	if token != nil || err == nil || !errors.Is(err, context.DeadlineExceeded) ||
		!strings.Contains(err.Error(), "provider deadline") || prompts != 1 || requests != 1 || browsers != 0 || stdout != "" {
		t.Fatalf("SDK early-expiry result: prompts=%d requests=%d browsers=%d stdout=%t error=%v",
			prompts, requests, browsers, stdout != "", err)
	}
}

func TestAcquireEntraDeviceCodeLatePromptCannotAffectRetry(t *testing.T) {
	draft := entraTestDraft(t)
	draft.Connection.AuthMethod = config.AuthEntraDeviceCode
	cfg, err := ValidateEntra(draft)
	if err != nil {
		t.Fatal(err)
	}
	first, cancel := context.WithCancel(context.Background())
	defer cancel()
	oldPrompts, newPrompts, calls := 0, 0, 0
	var oldPrompt func(context.Context, azidentity.DeviceCodeMessage) error
	_, err = acquireEntraWithDevice(first, cfg, func(DeviceCodePrompt) { oldPrompts++ }, nil,
		func(opts *azidentity.DeviceCodeCredentialOptions) (azcore.TokenCredential, error) {
			oldPrompt = opts.UserPrompt
			return entraTestCredential(func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
				calls++
				cancel()
				return azcore.AccessToken{}, context.Canceled
			}), nil
		})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("first attempt was not canceled: %v", err)
	}
	earlier, stop := context.WithTimeout(context.Background(), 17*time.Second)
	defer stop()
	wantDeadline, _ := earlier.Deadline()
	token, err := acquireEntraWithDevice(earlier, cfg, func(prompt DeviceCodePrompt) {
		newPrompts++
		if prompt.Code != "NEW-CODE" {
			t.Error("old callback changed the retry's prompt")
		}
	}, nil, func(opts *azidentity.DeviceCodeCredentialOptions) (azcore.TokenCredential, error) {
		return entraTestCredential(func(ctx context.Context, _ policy.TokenRequestOptions) (azcore.AccessToken, error) {
			calls++
			if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(wantDeadline) {
				t.Fatal("device sign-in ignored an earlier caller deadline")
			}
			if err := oldPrompt(context.Background(), azidentity.DeviceCodeMessage{UserCode: "OLD-CODE"}); !errors.Is(err, context.Canceled) {
				t.Fatal("canceled provider callback remained usable during retry")
			}
			callback, cancelCallback := context.WithCancel(ctx)
			cancelCallback()
			if err := opts.UserPrompt(callback, azidentity.DeviceCodeMessage{UserCode: "CANCELED-CODE"}); !errors.Is(err, context.Canceled) {
				t.Fatal("provider-canceled callback was posted")
			}
			if err := opts.UserPrompt(ctx, azidentity.DeviceCodeMessage{UserCode: "NEW-CODE"}); err != nil {
				return azcore.AccessToken{}, err
			}
			return azcore.AccessToken{Token: "nonfunctional-synthetic-credential", ExpiresOn: time.Now().Add(time.Hour)}, nil
		}), nil
	})
	if err != nil || token == nil || oldPrompts != 0 || newPrompts != 1 || calls != 2 {
		t.Fatalf("retry reused old callback state: old=%d new=%d requests=%d error=%v", oldPrompts, newPrompts, calls, err)
	}
}
