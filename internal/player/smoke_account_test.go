package player

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The sweep leaves the deploy's smoke account alone by its name, and the
// name is written in two places: here and in the deploy script. If the
// script's account is ever renamed and this constant is not, the sweep takes
// the new account as a bench account a day after it is created, and every
// deploy after that fails its smoke test. So the two are compared.
func TestSmokeAccountNameIsTheDeployScripts(t *testing.T) {
	script, err := os.ReadFile("../../.github/actions/deploy/deploy.sh")
	require.NoError(t, err)
	m := regexp.MustCompile(`\bSMOKE_USER=([A-Za-z0-9_]+)`).FindSubmatch(script)
	require.NotNil(t, m, "deploy.sh no longer sets SMOKE_USER; where is the smoke account named now?")
	assert.Equal(t, string(m[1]), SmokeAccountUsername,
		"the deploy's smoke account and the account the sweep spares have different names")
}

// The bench rule must name the smoke account. Whether the SQL then spares
// it is the integration test's to show (TestDeleteSweptRules, against
// Postgres); this only keeps the exclusion from being dropped unnoticed in a
// run without Docker.
func TestBenchRuleNamesTheSmokeAccount(t *testing.T) {
	rule := sweepPredicates[SweepBenchAccounts]
	assert.Contains(t, rule, "username <> '"+SmokeAccountUsername+"'")
	assert.False(t, strings.Contains(sweepPredicates[SweepInactiveGuests], SmokeAccountUsername),
		"the guest rule has no business with the smoke account")
}
