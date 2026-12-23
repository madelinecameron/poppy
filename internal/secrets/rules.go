package secrets

import (
	"bytes"
	"path"
	"strings"
)

// Detection is done by the shared rules in the redact package. This file maps
// the kind each match carries to a RuleID, which is what findings and the
// --rule filter use.
const (
	RulePrivateKey      RuleID = "private-key"
	RuleAWSAccessKeyID  RuleID = "aws-access-key-id"
	RuleAWSSecretKey    RuleID = "aws-secret-access-key"
	RuleGitHubToken     RuleID = "github-token"
	RuleAnthropicKey    RuleID = "anthropic-api-key"
	RuleProviderKey     RuleID = "provider-api-key"
	RuleSlackToken      RuleID = "slack-token"
	RuleSlackWebhook    RuleID = "slack-webhook"
	RuleStripeSecretKey RuleID = "stripe-secret-key"
	RuleGitLabToken     RuleID = "gitlab-token"
	RuleDiscordWebhook  RuleID = "discord-webhook"
	RuleDiscordToken    RuleID = "discord-token"
	RuleGoogleKey       RuleID = "google-key"
	RuleGoogleToken     RuleID = "google-token"
	RuleVaultToken      RuleID = "vault-token"
	RuleTailscaleKey    RuleID = "tailscale-key"
	RuleLinearKey       RuleID = "linear-key"
	RuleNPMToken        RuleID = "npm-token"
	RuleAgeKey          RuleID = "age-key"
	RuleJWT             RuleID = "jwt"
	RuleEnvAssignment   RuleID = "env-secret-assignment"
)

var allRules = []RuleID{
	RulePrivateKey, RuleAWSAccessKeyID, RuleAWSSecretKey, RuleGitHubToken,
	RuleAnthropicKey, RuleProviderKey, RuleSlackToken, RuleSlackWebhook,
	RuleStripeSecretKey, RuleGitLabToken, RuleDiscordWebhook, RuleDiscordToken,
	RuleGoogleKey, RuleGoogleToken, RuleVaultToken, RuleTailscaleKey,
	RuleLinearKey, RuleNPMToken, RuleAgeKey, RuleJWT, RuleEnvAssignment,
}

// Rules lists the identifiers of every rule, for documentation and for the CLI
// to validate a --rule filter against.
func Rules() []RuleID { return append([]RuleID(nil), allRules...) }

// ruleFor maps a match to its rule. value is the matched text; it is only
// looked at here and never returned.
func ruleFor(kind, value string) RuleID {
	switch kind {
	case "private key", "private key line":
		return RulePrivateKey
	case "aws key":
		if !notExample([][]byte{[]byte(value)}) {
			return ""
		}
		return RuleAWSAccessKeyID
	case "github token":
		return RuleGitHubToken
	case "api key":
		if strings.HasPrefix(value, "sk-ant-") {
			return RuleAnthropicKey
		}
		return RuleProviderKey
	case "stripe key":
		return RuleStripeSecretKey
	case "slack token", "slack webhook", "gitlab token", "discord webhook",
		"discord token", "google key", "google token", "vault token",
		"tailscale key", "linear key", "npm token", "age key", "jwt":
		return RuleID(strings.ReplaceAll(kind, " ", "-"))
	}
	if strings.NewReplacer("_", "", "-", "").Replace(kind) == "awssecretaccesskey" {
		return RuleAWSSecretKey
	}
	return RuleEnvAssignment
}

// envShaped reports whether a path is a dotenv file poppy will read
// assignments from. The rule is restricted to these because `SOMETHING_KEY =
// value` is ordinary source code everywhere else and flagging it fleet-wide
// would bury the real findings.
//
// Templates are excluded. A checked-in .env.example holding a generated
// development secret under a name like SESSION_SECRET is indistinguishable
// from a leak by shape alone, and it is the single most common thing a dotenv
// rule gets wrong; the filename is the author saying which it is. The
// self-identifying rules (a private key block, an AWS key id, a live Stripe
// key) still apply to those files, so naming a file .example excuses a
// placeholder and never excuses a real credential.
func envShaped(p string) bool {
	base := path.Base(p)
	if isTemplateName(base) {
		return false
	}
	switch {
	case base == ".env" || base == ".envrc":
		return true
	case strings.HasPrefix(base, ".env."):
		return true
	case strings.HasSuffix(base, ".env"):
		return true
	}
	return false
}

var templateMarkers = []string{".example", ".sample", ".template", ".dist", ".defaults", ".tpl"}

func isTemplateName(base string) bool {
	lower := strings.ToLower(base)
	for _, marker := range templateMarkers {
		if strings.HasSuffix(lower, marker) || strings.Contains(lower, marker+".") {
			return true
		}
	}
	return strings.HasPrefix(lower, "example.") || lower == "env.example"
}

// notExample rejects the credential shapes that appear verbatim in vendor
// documentation, of which AKIAIOSFODNN7EXAMPLE is the one that turns up most.
func notExample(m [][]byte) bool {
	return !bytes.Contains(bytes.ToUpper(m[0]), []byte("EXAMPLE"))
}
