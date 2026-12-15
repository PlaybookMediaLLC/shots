package hooks

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/github"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/integration"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/oauthapp"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/oauthauthorization"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/oauthselfhostedauthorization"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/organization"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/thirdparty"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/user"
)

// RedactedPlaceholder replaces sensitive values in logs, diagnostics, and sanitized errors.
const RedactedPlaceholder = "[REDACTED]"

// sensitiveFieldsByEntity maps every social entity type to the set of Field.Sensitive()
// and secret-bearing column StorageKeys (and snake_case aliases) that MUST NEVER appear
// in logs, traces, audit payloads, or hook error messages.
var sensitiveFieldsByEntity = map[string]map[string]struct{}{
	ent.TypeIntegration: {
		integration.FieldToken:                 {},
		integration.FieldRefreshToken:          {},
		integration.FieldCustomInstanceDetails: {},
		"refresh_token":                        {},
		"custom_instance_details":              {},
	},
	ent.TypeThirdParty: {
		thirdparty.FieldAPIKey: {},
		"api_key":              {},
	},
	ent.TypeOAuthApp: {
		oauthapp.FieldClientSecret: {},
		"client_secret":            {},
	},
	ent.TypeOAuthAuthorization: {
		oauthauthorization.FieldAccessToken:       {},
		oauthauthorization.FieldAuthorizationCode: {},
		"access_token":       {},
		"authorization_code": {},
	},
	ent.TypeOAuthSelfHostedAuthorization: {
		oauthselfhostedauthorization.FieldAPIKey:            {},
		oauthselfhostedauthorization.FieldAccessToken:       {},
		oauthselfhostedauthorization.FieldAuthorizationCode: {},
		"api_key":            {},
		"access_token":       {},
		"authorization_code": {},
	},
	ent.TypeUser: {
		user.FieldPassword: {},
	},
	ent.TypeGitHub: {
		github.FieldToken: {},
	},
	ent.TypeOrganization: {
		organization.FieldAPIKey: {},
		"api_key":                {},
	},
}

// sensitiveNameTokens catches any newly added credential-like field name by defense-in-depth.
var sensitiveNameTokens = []string{
	"token",
	"secret",
	"password",
	"apikey",
	"api_key",
	"authorizationcode",
	"authorization_code",
	"custominstancedetails",
	"custom_instance_details",
}

// IsSensitiveField reports whether fieldName on entity holds sensitive credential
// or secret material that must never be logged, serialized, or echoed in errors.
func IsSensitiveField(entity, fieldName string) bool {
	if fields, ok := sensitiveFieldsByEntity[entity]; ok {
		if _, found := fields[fieldName]; found {
			return true
		}
	}
	lower := strings.ToLower(strings.TrimSpace(fieldName))
	for _, tok := range sensitiveNameTokens {
		if strings.Contains(lower, tok) {
			return true
		}
	}
	return false
}

// SensitiveFieldsForEntity returns the sorted list of canonical StorageKey sensitive
// fields registered for entity.
func SensitiveFieldsForEntity(entity string) []string {
	fields, ok := sensitiveFieldsByEntity[entity]
	if !ok {
		return nil
	}
	out := make([]string, 0, len(fields))
	for name := range fields {
		if !strings.Contains(name, "_") {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// RedactFieldValue returns RedactedPlaceholder if (entity, fieldName) is sensitive,
// otherwise returns val unchanged.
func RedactFieldValue(entity, fieldName string, val any) any {
	if IsSensitiveField(entity, fieldName) {
		return RedactedPlaceholder
	}
	return val
}

// SafeMutationFields returns a sorted, secret-free list of mutated and cleared
// field names on m. Sensitive fields are annotated with "[redacted]" and NO
// field values are ever included.
func SafeMutationFields(m ent.Mutation) []string {
	if m == nil {
		return nil
	}
	entity := m.Type()
	seen := make(map[string]struct{})
	out := make([]string, 0, len(m.Fields())+len(m.ClearedFields()))

	for _, name := range m.Fields() {
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		if IsSensitiveField(entity, name) {
			out = append(out, name+"[redacted]")
		} else {
			out = append(out, name)
		}
	}
	for _, name := range m.ClearedFields() {
		key := "clear:" + name
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		if IsSensitiveField(entity, name) {
			out = append(out, key+"[redacted]")
		} else {
			out = append(out, key)
		}
	}
	slices.Sort(out)
	return out
}

// SanitizeError ensures err's message does not accidentally echo the raw string
// value of any sensitive field present on m. If a sensitive secret value appears
// inside err.Error(), SanitizeError returns a wrapped error with the raw secret
// replaced by RedactedPlaceholder while preserving errors.Is / errors.As via
// a safe wrapper.
func SanitizeError(err error, m ent.Mutation) error {
	if err == nil || m == nil {
		return err
	}
	msg := err.Error()
	sanitized := msg
	entity := m.Type()
	for _, name := range m.Fields() {
		if !IsSensitiveField(entity, name) {
			continue
		}
		val, ok := readMutationString(m, name)
		if !ok || len(val) < 4 {
			continue
		}
		if strings.Contains(sanitized, val) {
			sanitized = strings.ReplaceAll(sanitized, val, RedactedPlaceholder)
		}
	}
	if sanitized == msg {
		return err
	}
	return &redactedError{msg: sanitized, cause: err}
}

type redactedError struct {
	msg   string
	cause error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.cause }

// IsRedactedError reports whether err was sanitized by SanitizeError.
func IsRedactedError(err error) bool {
	var re *redactedError
	return errors.As(err, &re)
}

func readMutationString(m ent.Mutation, name string) (string, bool) {
	raw, ok := m.Field(name)
	if !ok {
		return "", false
	}
	switch v := raw.(type) {
	case string:
		return v, true
	case *string:
		if v == nil {
			return "", false
		}
		return *v, true
	default:
		return "", false
	}
}

func readMutationOldString(ctx context.Context, m ent.Mutation, name string) (string, error) {
	raw, err := m.OldField(ctx, name)
	if err != nil {
		return "", err
	}
	switch v := raw.(type) {
	case string:
		return v, nil
	case *string:
		if v == nil {
			return "", nil
		}
		return *v, nil
	default:
		return "", nil
	}
}
