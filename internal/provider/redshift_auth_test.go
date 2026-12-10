// Copyright Monte Carlo AI, Inc.
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// Redshift credentials authenticate with a password, with the collection agent's own IAM role,
// or by assuming a role. These pin how the provider carries that choice: configurations written
// before it existed keep planning clean, a value left out of the configuration is never sent as
// an empty string, and each mode can be imported.

// redshiftAuthAttributes are the attributes that choose and describe the authentication mode.
var redshiftAuthAttributes = []string{
	"auth_type", "assumable_role", "external_id", "aws_region", "cluster_identifier", "workgroup_name",
}

func redshiftSchema(t *testing.T) schema.Schema {
	t.Helper()
	var sr resource.SchemaResponse
	NewRedshiftCredentialsResource().Schema(context.Background(), resource.SchemaRequest{}, &sr)
	if sr.Diagnostics.HasError() {
		t.Fatalf("schema: %v", sr.Diagnostics)
	}
	return sr.Schema
}

func redshiftStringAttribute(t *testing.T, s schema.Schema, name string) schema.StringAttribute {
	t.Helper()
	a, ok := s.Attributes[name].(schema.StringAttribute)
	if !ok {
		t.Fatalf("redshift_credentials has no string attribute %q", name)
	}
	return a
}

// Optional and computed. A configuration that leaves auth_type or assumable_role out plans the value
// in state when nothing else changes, and unknown, left out of the update, when something else does.
// The update clears external_id, aws_region, cluster_identifier and workgroup_name on null, so
// leaving one of those out plans null and sends null. The planning tests below pin both cases.
func TestRedshiftAuthAttributesAreOptionalAndComputed(t *testing.T) {
	s := redshiftSchema(t)
	for _, name := range redshiftAuthAttributes {
		a := redshiftStringAttribute(t, s, name)
		if !a.Optional || !a.Computed {
			t.Errorf("%s: Optional=%v Computed=%v, want both", name, a.Optional, a.Computed)
		}
	}
}

// The password, and the user, are needed only for `password`; the IAM modes go without them.
func TestRedshiftPasswordAndUserAreOptional(t *testing.T) {
	s := redshiftSchema(t)
	for _, name := range []string{"password_wo", "password_wo_version", "user"} {
		if s.Attributes[name].IsRequired() {
			t.Errorf("%s is required, want optional", name)
		}
	}
}

// The API reads `""` as "clear this override" and an empty `auth_type` as "keep the mode", so
// a practitioner's empty string must fail at plan time rather than reach the API.
func TestRedshiftAuthAttributesRefuseAnEmptyString(t *testing.T) {
	ctx := context.Background()
	s := redshiftSchema(t)
	for _, name := range redshiftAuthAttributes {
		a := redshiftStringAttribute(t, s, name)
		refused := false
		for _, v := range a.Validators {
			var resp validator.StringResponse
			v.ValidateString(ctx, validator.StringRequest{Path: path.Root(name), ConfigValue: types.StringValue("")}, &resp)
			refused = refused || resp.Diagnostics.HasError()
		}
		if !refused {
			t.Errorf("%s accepts an empty string", name)
		}
	}
}

// redshiftOut is a response carrying every field the API returns: the given ones set, the rest
// null, as the API sends them.
func redshiftOut(set map[string]any) string {
	out := map[string]any{
		"id": "3c6f1d2a-8b4e-4f7a-9c0d-1e2f3a4b5c6d", "connection_type": "redshift",
		"storage_type": "mc_managed", "created_time": "2026-12-01T00:00:00Z", "port": 5439,
		"db_name": "analytics", "host": "example.abc123xyz.us-east-1.redshift.amazonaws.com",
		"ssl_ca_data": nil, "ssl_disabled": nil, "ssl_verify_cert": nil, "ssl_verify_identity": nil,
		"ssl_skip_cert_verification": nil, "user": nil, "assumable_role": nil, "external_id": nil,
		"aws_region": nil, "cluster_identifier": nil, "workgroup_name": nil,
	}
	for k, v := range set {
		out[k] = v
	}
	raw, err := json.Marshal(out)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

var (
	redshiftPasswordOut = redshiftOut(map[string]any{"user": "monte_carlo", "auth_type": "password"})
	redshiftIAMOut      = redshiftOut(map[string]any{
		"auth_type": "iam", "aws_region": "us-east-1", "cluster_identifier": "example",
	})
	redshiftAssumeRoleOut = redshiftOut(map[string]any{
		"host": "custom-endpoint.example.com", "user": "monte_carlo", "auth_type": "iam_assume_role",
		"assumable_role": "arn:aws:iam::000000000000:role/example-role",
		"external_id":    "example-external-id", "aws_region": "eu-west-1", "workgroup_name": "example-workgroup",
	})
)

func unknownString() tftypes.Value { return tftypes.NewValue(tftypes.String, tftypes.UnknownValue) }

func nullBool() tftypes.Value { return tftypes.NewValue(tftypes.Bool, nil) }

const redshiftID = "3c6f1d2a-8b4e-4f7a-9c0d-1e2f3a4b5c6d"

// redshiftWithBase is the given attributes over the ones every Redshift configuration sets.
func redshiftWithBase(set map[string]tftypes.Value) map[string]tftypes.Value {
	m := map[string]tftypes.Value{
		"host": str("example.abc123xyz.us-east-1.redshift.amazonaws.com"), "port": num(5439),
		"db_name": str("analytics"),
	}
	for k, v := range set {
		m[k] = v
	}
	return m
}

// redshiftState is stored credentials: the configuration's attributes plus what the API returned.
// The API returns null for an SSL option nobody set, as redshiftOut does.
func redshiftState(set map[string]tftypes.Value) map[string]tftypes.Value {
	m := redshiftWithBase(map[string]tftypes.Value{
		"id": str(redshiftID), "connection_type": str("redshift"), "storage_type": str("mc_managed"),
		"created_time": str("2026-12-01T00:00:00Z"), "ssl_disabled": nullBool(),
		"ssl_skip_cert_verification": nullBool(), "ssl_verify_cert": nullBool(),
		"ssl_verify_identity": nullBool(),
	})
	for k, v := range set {
		m[k] = v
	}
	return m
}

// redshiftPlan is what Terraform plans for config over prior (nil to create): Terraform's proposed
// new state (the configuration, with each computed attribute it leaves out taken from prior and
// each write-only one null), then the provider's PlanResourceChange on top of it.
func redshiftPlan(t *testing.T, prior, config map[string]tftypes.Value) (tftypes.Value, []*tftypes.AttributePath) {
	t.Helper()
	ctx := context.Background()
	s := redshiftSchema(t)
	typ := s.Type().TerraformType(ctx)
	for name := range config {
		if _, ok := s.Attributes[name]; !ok {
			t.Fatalf("redshift_credentials has no attribute %q", name)
		}
	}
	priorV := tftypes.NewValue(typ, nil)
	if prior != nil {
		priorV = object(typ, prior)
	}
	proposed := map[string]tftypes.Value{}
	for name, a := range s.Attributes {
		v, set := config[name]
		switch {
		case a.IsWriteOnly():
		case set && !v.IsNull():
			proposed[name] = v
		case a.IsComputed() && prior != nil:
			if pv, ok := prior[name]; ok {
				proposed[name] = pv
			}
		}
	}
	dv := func(v tftypes.Value) *tfprotov6.DynamicValue {
		d, err := tfprotov6.NewDynamicValue(typ, v)
		if err != nil {
			t.Fatal(err)
		}
		return &d
	}
	srv := redshiftServer(t)
	resp, err := srv.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
		TypeName: "montecarlo_redshift_credentials", PriorState: dv(priorV),
		ProposedNewState: dv(object(typ, proposed)), Config: dv(object(typ, config)),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range resp.Diagnostics {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatalf("plan: %s: %s", d.Summary, d.Detail)
		}
	}
	planned, err := resp.PlannedState.Unmarshal(typ)
	if err != nil {
		t.Fatal(err)
	}
	return planned, resp.RequiresReplace
}

func redshiftServer(t *testing.T) tfprotov6.ProviderServer {
	t.Helper()
	srv, err := providerserver.NewProtocol6WithError(New()())()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{}); err != nil {
		t.Fatal(err)
	}
	return srv
}

func redshiftAttributes(t *testing.T, v tftypes.Value) map[string]tftypes.Value {
	t.Helper()
	var m map[string]tftypes.Value
	if err := v.As(&m); err != nil {
		t.Fatal(err)
	}
	return m
}

// redshiftApply plans config over prior, then creates (prior nil) or updates with that plan the way
// Terraform does, against an API answering response. It returns the plan and the request body.
func redshiftApply(t *testing.T, prior, config map[string]tftypes.Value, response string) (map[string]tftypes.Value, map[string]any) {
	t.Helper()
	ctx := context.Background()
	planned, _ := redshiftPlan(t, prior, config)
	api := &apiRecorder{response: response}
	r, empty := configured(t, NewRedshiftCredentialsResource, api.client(t))
	typ := empty.Schema.Type().TerraformType(ctx)
	plan := tfsdk.Plan{Schema: empty.Schema, Raw: planned}
	cfg := tfsdk.Config{Schema: empty.Schema, Raw: object(typ, config)}
	if prior == nil {
		created := resource.CreateResponse{State: empty}
		r.Create(ctx, resource.CreateRequest{Plan: plan, Config: cfg}, &created)
		if created.Diagnostics.HasError() {
			t.Fatalf("create: %v", created.Diagnostics)
		}
	} else {
		state := tfsdk.State{Schema: empty.Schema, Raw: object(typ, prior)}
		updated := resource.UpdateResponse{State: state}
		r.Update(ctx, resource.UpdateRequest{Plan: plan, Config: cfg, State: state}, &updated)
		if updated.Diagnostics.HasError() {
			t.Fatalf("update: %v", updated.Diagnostics)
		}
	}
	return redshiftAttributes(t, planned), api.body
}

func redshiftWantLeftOut(t *testing.T, body map[string]any, names ...string) {
	t.Helper()
	for _, name := range names {
		if v, sent := body[name]; sent {
			t.Errorf("sent %s = %v, want it left out", name, v)
		}
	}
}

func redshiftWantSent(t *testing.T, body map[string]any, want map[string]any) {
	t.Helper()
	for name, w := range want {
		if got, sent := body[name]; !sent || got != w {
			t.Errorf("sent %s = %v (present: %v), want %v", name, got, sent, w)
		}
	}
}

var (
	redshiftRole        = str("arn:aws:iam::000000000000:role/example-role")
	redshiftPasswordCfg = map[string]tftypes.Value{
		"user": str("monte_carlo"), "password_wo": str("not-a-real-password"), "password_wo_version": num(1),
	}
)

func redshiftWith(base map[string]tftypes.Value, set map[string]tftypes.Value) map[string]tftypes.Value {
	m := map[string]tftypes.Value{}
	for k, v := range base {
		m[k] = v
	}
	for k, v := range set {
		m[k] = v
	}
	return m
}

// A configuration written before auth_type existed, against the state the previous provider left
// (no auth attributes at all) or the state after the first refresh (auth_type read back as
// password), plans no change.
func TestARedshiftConfigurationWrittenBeforeAuthTypePlansNoChange(t *testing.T) {
	config := redshiftWithBase(redshiftPasswordCfg)
	for name, prior := range map[string]map[string]tftypes.Value{
		"state from the previous provider": redshiftState(redshiftWith(redshiftPasswordCfg, map[string]tftypes.Value{"password_wo": nullString()})),
		"state after a refresh": redshiftState(redshiftWith(redshiftPasswordCfg, map[string]tftypes.Value{
			"password_wo": nullString(), "auth_type": str("password"),
		})),
	} {
		t.Run(name, func(t *testing.T) {
			planned, replace := redshiftPlan(t, prior, config)
			typ := redshiftSchema(t).Type().TerraformType(context.Background())
			if diff, err := object(typ, prior).Diff(planned); err != nil || len(diff) != 0 {
				t.Errorf("planned a change: %v %v", diff, err)
			}
			if len(replace) != 0 {
				t.Errorf("planned a replacement of %v", replace)
			}
		})
	}
}

var redshiftAssumeRoleState = redshiftState(map[string]tftypes.Value{
	"user": str("monte_carlo"), "auth_type": str("iam_assume_role"), "assumable_role": redshiftRole,
	"external_id": str("example-external-id"), "aws_region": str("eu-west-1"),
	"workgroup_name": str("example-workgroup"),
})

var redshiftAssumeRoleCfg = redshiftWithBase(map[string]tftypes.Value{
	"user": str("monte_carlo"), "auth_type": str("iam_assume_role"), "assumable_role": redshiftRole,
	"external_id": str("example-external-id"), "aws_region": str("eu-west-1"),
	"workgroup_name": str("example-workgroup"),
})

// A new external ID updates the credentials in place and is sent as configured.
func TestChangingTheRedshiftExternalIDUpdatesInPlace(t *testing.T) {
	config := redshiftWith(redshiftAssumeRoleCfg, map[string]tftypes.Value{"external_id": str("another-external-id")})
	if _, replace := redshiftPlan(t, redshiftAssumeRoleState, config); len(replace) != 0 {
		t.Fatalf("planned a replacement of %v", replace)
	}
	_, body := redshiftApply(t, redshiftAssumeRoleState, config, redshiftAssumeRoleOut)
	redshiftWantSent(t, body, map[string]any{"external_id": "another-external-id"})
}

// An external ID left as it is, beside another change, is sent as it is rather than cleared.
func TestAnUnchangedRedshiftExternalIDIsSentAsItIs(t *testing.T) {
	config := redshiftWith(redshiftAssumeRoleCfg, map[string]tftypes.Value{"port": num(5440)})
	_, body := redshiftApply(t, redshiftAssumeRoleState, config, redshiftAssumeRoleOut)
	redshiftWantSent(t, body, map[string]any{"external_id": "example-external-id", "port": float64(5440)})
}

// Removing auth attributes from the configuration, beside another change, clears the ones the
// update clears on null: each one state holds plans null and is sent as null. auth_type and
// assumable_role plan unknown and are left out, so the stored mode and role stay. cluster_identifier,
// which state does not hold, plans null and is left out. Nothing is sent as an empty string.
func TestRemovingRedshiftAuthAttributesFromTheConfigurationClearsTheOnesTheUpdateClears(t *testing.T) {
	config := redshiftWithBase(map[string]tftypes.Value{"user": str("monte_carlo"), "port": num(5440)})
	planned, body := redshiftApply(t, redshiftAssumeRoleState, config, redshiftAssumeRoleOut)
	for _, name := range []string{"external_id", "aws_region", "workgroup_name", "cluster_identifier"} {
		if !planned[name].IsNull() {
			t.Errorf("planned %s = %v, want null", name, planned[name])
		}
	}
	for _, name := range []string{"auth_type", "assumable_role"} {
		if planned[name].IsKnown() {
			t.Errorf("planned %s = %v, want unknown", name, planned[name])
		}
	}
	redshiftWantSent(t, body, map[string]any{"external_id": nil, "aws_region": nil, "workgroup_name": nil})
	redshiftWantLeftOut(t, body, "auth_type", "assumable_role", "cluster_identifier")
}

// redshiftClearOnNull is every attribute the update clears on null.
var redshiftClearOnNull = []string{
	"external_id", "aws_region", "cluster_identifier", "workgroup_name", "ssl_ca_data", "ssl_disabled",
	"ssl_skip_cert_verification",
}

// An attribute the update clears on null that state does not hold and the configuration leaves
// out plans null beside another change, not "known after apply": the API never fills one on its
// own. It is left out of the update, as before. The unmarked user, ssl_verify_cert and
// ssl_verify_identity are not touched: left out of the configuration they plan unknown and are
// left out, so the API keeps what it holds.
func TestAnUnsetRedshiftAttributeTheUpdateClearsPlansNullBesideAnotherChange(t *testing.T) {
	prior := redshiftState(redshiftWith(redshiftPasswordCfg, map[string]tftypes.Value{
		"password_wo": nullString(), "auth_type": str("password"),
	}))
	config := redshiftWithBase(map[string]tftypes.Value{
		"auth_type": str("password"), "password_wo_version": num(1), "port": num(5440),
	})
	planned, body := redshiftApply(t, prior, config, redshiftPasswordOut)
	for _, name := range redshiftClearOnNull {
		if !planned[name].IsKnown() || !planned[name].IsNull() {
			t.Errorf("planned %s = %v, want null", name, planned[name])
		}
	}
	for _, name := range []string{"user", "ssl_verify_cert", "ssl_verify_identity"} {
		if planned[name].IsKnown() {
			t.Errorf("planned %s = %v, want unknown", name, planned[name])
		}
	}
	redshiftWantLeftOut(t, body, append(redshiftClearOnNull, "user", "ssl_verify_cert", "ssl_verify_identity")...)
	redshiftWantSent(t, body, map[string]any{"port": float64(5440)})
}

// Each attribute the update clears on null that the configuration sets plans the configured
// value, whether or not state holds one.
func TestAConfiguredRedshiftAttributeTheUpdateClearsPlansTheConfiguredValue(t *testing.T) {
	prior := redshiftState(redshiftWith(redshiftPasswordCfg, map[string]tftypes.Value{
		"password_wo": nullString(), "auth_type": str("password"),
	}))
	set := map[string]tftypes.Value{
		"external_id": str("example-external-id"), "aws_region": str("eu-west-1"),
		"cluster_identifier": str("example"), "workgroup_name": str("example-workgroup"),
		"ssl_ca_data": str("not-a-real-certificate"), "ssl_disabled": tftypes.NewValue(tftypes.Bool, false),
		"ssl_skip_cert_verification": tftypes.NewValue(tftypes.Bool, true),
	}
	config := redshiftWithBase(redshiftWith(redshiftPasswordCfg, set))
	planned, _ := redshiftPlan(t, prior, config)
	got := redshiftAttributes(t, planned)
	for _, name := range redshiftClearOnNull {
		if !got[name].Equal(set[name]) {
			t.Errorf("planned %s = %v, want %v", name, got[name], set[name])
		}
	}
}

// Creating credentials leaves the attributes the update clears on null to the API: one the
// configuration leaves out plans unknown, as before.
func TestCreatingRedshiftCredentialsLeavesUnsetAttributesTheUpdateClearsUnknown(t *testing.T) {
	planned, _ := redshiftPlan(t, nil, redshiftWithBase(redshiftPasswordCfg))
	got := redshiftAttributes(t, planned)
	for _, name := range redshiftClearOnNull {
		if got[name].IsKnown() {
			t.Errorf("planned %s = %v, want unknown", name, got[name])
		}
	}
}

// An SSL option stored as false that the configuration leaves out, such as on imported
// credentials, plans null and is sent as null. The collector reads an absent ssl_disabled or
// ssl_skip_cert_verification as false, so the cleared option behaves as before. ssl_verify_cert
// and ssl_verify_identity read absent as true, so the update never clears them on null: they keep
// what state holds and are sent as it.
func TestAStoredRedshiftSSLOptionTheConfigurationLeavesOutIsCleared(t *testing.T) {
	prior := redshiftWith(redshiftAssumeRoleState, map[string]tftypes.Value{
		"ssl_disabled": tftypes.NewValue(tftypes.Bool, false), "ssl_skip_cert_verification": tftypes.NewValue(tftypes.Bool, false),
		"ssl_verify_cert": tftypes.NewValue(tftypes.Bool, false), "ssl_verify_identity": tftypes.NewValue(tftypes.Bool, false),
	})
	planned, body := redshiftApply(t, prior, redshiftAssumeRoleCfg, redshiftAssumeRoleOut)
	for _, name := range []string{"ssl_disabled", "ssl_skip_cert_verification"} {
		if !planned[name].IsNull() {
			t.Errorf("planned %s = %v, want null", name, planned[name])
		}
	}
	for _, name := range []string{"ssl_verify_cert", "ssl_verify_identity"} {
		if planned[name].IsNull() {
			t.Errorf("planned %s = null, want it kept", name)
		}
	}
	redshiftWantSent(t, body, map[string]any{
		"ssl_disabled": nil, "ssl_skip_cert_verification": nil,
		"ssl_verify_cert": false, "ssl_verify_identity": false,
	})
}

// Switching to iam with the role removed from the configuration plans the role unknown, so the
// update sends the new mode without the old role. The API drops the fields of the mode it leaves.
// The external ID the configuration also removed plans null and is sent as null.
func TestSwitchingRedshiftCredentialsToIAMSendsTheModeWithoutTheOldRole(t *testing.T) {
	config := redshiftWithBase(map[string]tftypes.Value{"auth_type": str("iam"), "aws_region": str("eu-west-1")})
	planned, body := redshiftApply(t, redshiftAssumeRoleState, config, redshiftIAMOut)
	if planned["assumable_role"].IsKnown() {
		t.Errorf("planned assumable_role = %v, want unknown", planned["assumable_role"])
	}
	if !planned["external_id"].IsNull() {
		t.Errorf("planned external_id = %v, want null", planned["external_id"])
	}
	redshiftWantSent(t, body, map[string]any{"auth_type": "iam", "external_id": nil})
	redshiftWantLeftOut(t, body, "assumable_role", "password")
}

// Switching back to password takes auth_type set explicitly, with the password. The IAM fields
// state holds and the configuration no longer names are sent as null; the ones state does not hold
// are not sent.
func TestSwitchingRedshiftCredentialsToPasswordSendsTheModeAndThePassword(t *testing.T) {
	iamState := redshiftState(map[string]tftypes.Value{
		"auth_type": str("iam"), "aws_region": str("us-east-1"), "cluster_identifier": str("example"),
	})
	config := redshiftWithBase(redshiftWith(redshiftPasswordCfg, map[string]tftypes.Value{"auth_type": str("password")}))
	_, body := redshiftApply(t, iamState, config, redshiftPasswordOut)
	redshiftWantSent(t, body, map[string]any{
		"auth_type": "password", "password": "not-a-real-password", "user": "monte_carlo",
		"aws_region": nil, "cluster_identifier": nil,
	})
	redshiftWantLeftOut(t, body, "assumable_role", "external_id")
}

// Creating sends what the configuration sets for its mode and nothing it leaves out.
func TestCreatingRedshiftCredentialsInEachAuthMode(t *testing.T) {
	for _, tc := range []struct {
		name, response string
		config         map[string]tftypes.Value
		sent           map[string]any
		leftOut        []string
	}{
		{"password, with no auth_type", redshiftPasswordOut, redshiftWithBase(redshiftPasswordCfg),
			map[string]any{"user": "monte_carlo", "password": "not-a-real-password"},
			redshiftAuthAttributes},
		{"iam", redshiftIAMOut, redshiftWithBase(map[string]tftypes.Value{
			"auth_type": str("iam"), "aws_region": str("us-east-1"), "cluster_identifier": str("example"),
		}), map[string]any{"auth_type": "iam", "aws_region": "us-east-1", "cluster_identifier": "example"},
			[]string{"user", "password", "assumable_role", "external_id", "workgroup_name"}},
		{"iam_assume_role", redshiftAssumeRoleOut, redshiftAssumeRoleCfg, map[string]any{
			"auth_type": "iam_assume_role", "assumable_role": "arn:aws:iam::000000000000:role/example-role",
			"external_id": "example-external-id", "aws_region": "eu-west-1", "workgroup_name": "example-workgroup",
		}, []string{"password", "cluster_identifier"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, body := redshiftApply(t, nil, tc.config, tc.response)
			redshiftWantSent(t, body, tc.sent)
			redshiftWantLeftOut(t, body, tc.leftOut...)
		})
	}
}

// Import takes the id alone, and the read that follows fills in whichever mode is stored.
func TestRedshiftCredentialsImportInEachAuthMode(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, response string
		want           map[string]string // attribute -> value; every other auth attribute is null
	}{
		{"password", redshiftPasswordOut, map[string]string{"auth_type": "password"}},
		{"iam", redshiftIAMOut, map[string]string{
			"auth_type": "iam", "aws_region": "us-east-1", "cluster_identifier": "example",
		}},
		{"iam_assume_role", redshiftAssumeRoleOut, map[string]string{
			"auth_type": "iam_assume_role", "assumable_role": "arn:aws:iam::000000000000:role/example-role",
			"external_id": "example-external-id", "aws_region": "eu-west-1", "workgroup_name": "example-workgroup",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &apiRecorder{response: tc.response}
			r, empty := configured(t, NewRedshiftCredentialsResource, api.client(t))
			imported := resource.ImportStateResponse{State: empty}
			r.(resource.ResourceWithImportState).ImportState(ctx, resource.ImportStateRequest{ID: "3c6f1d2a-8b4e-4f7a-9c0d-1e2f3a4b5c6d"}, &imported)
			if imported.Diagnostics.HasError() {
				t.Fatalf("import: %v", imported.Diagnostics)
			}
			read := resource.ReadResponse{State: imported.State}
			r.Read(ctx, resource.ReadRequest{State: imported.State}, &read)
			if read.Diagnostics.HasError() {
				t.Fatalf("read: %v", read.Diagnostics)
			}
			for _, name := range redshiftAuthAttributes {
				got := stateString(t, read.State, path.Root(name))
				if want, ok := tc.want[name]; ok {
					if got.ValueString() != want {
						t.Errorf("%s = %s, want %q", name, got, want)
					}
				} else if !got.IsNull() {
					t.Errorf("%s = %s, want null", name, got)
				}
			}
		})
	}
}

// validateRedshiftConfig runs Terraform's config validation through the provider server.
func validateRedshiftConfig(t *testing.T, set map[string]tftypes.Value) []*tfprotov6.Diagnostic {
	t.Helper()
	ctx := context.Background()
	s := redshiftSchema(t)
	for name := range set {
		if _, ok := s.Attributes[name]; !ok {
			t.Fatalf("redshift_credentials has no attribute %q", name)
		}
	}
	typ := s.Type().TerraformType(ctx)
	base := map[string]tftypes.Value{
		"host": str("custom-endpoint.example.com"), "port": num(5439), "db_name": str("analytics"),
	}
	for k, v := range set {
		base[k] = v
	}
	cfg, err := tfprotov6.NewDynamicValue(typ, object(typ, base))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := redshiftServer(t).ValidateResourceConfig(ctx, &tfprotov6.ValidateResourceConfigRequest{
		TypeName: "montecarlo_redshift_credentials", Config: &cfg,
		ClientCapabilities: &tfprotov6.ValidateResourceConfigClientCapabilities{WriteOnlyAttributesAllowed: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	var errs []*tfprotov6.Diagnostic
	for _, d := range resp.Diagnostics {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			errs = append(errs, d)
		}
	}
	return errs
}

// An auth type that does not exist, or a role that is not an IAM role ARN, fails validation.
func TestRedshiftConfigValidationRefusesAnUnknownModeAndAMalformedRole(t *testing.T) {
	for name, set := range map[string]map[string]tftypes.Value{
		"an unknown auth_type": {"auth_type": str("oauth")},
		"a role that is not an IAM role ARN": {
			"auth_type": str("iam_assume_role"), "assumable_role": str("monte-carlo-redshift"),
		},
	} {
		t.Run(name, func(t *testing.T) {
			if errs := validateRedshiftConfig(t, set); len(errs) == 0 {
				t.Error("config validates, want an error")
			}
		})
	}
}

// The provider does not refuse combinations no mode accepts, such as a role with `iam` or both a
// cluster and a workgroup: the API refuses them when the change is applied. Each mode's own
// configuration must still pass validation.
func TestRedshiftConfigValidationAcceptsEachMode(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  map[string]tftypes.Value
	}{
		{"password, as written before auth_type existed", map[string]tftypes.Value{"user": str("monte_carlo"), "password_wo": str("not-a-real-password"), "password_wo_version": num(1)}},
		{"iam", map[string]tftypes.Value{"auth_type": str("iam"), "cluster_identifier": str("example"), "aws_region": str("us-east-1")}},
		{"iam_assume_role", map[string]tftypes.Value{"auth_type": str("iam_assume_role"), "assumable_role": str("arn:aws:iam::000000000000:role/example-role"), "external_id": str("example-external-id"), "workgroup_name": str("example-workgroup")}},
		// Unknown until apply, as when it comes from another resource: nothing to judge yet.
		{"iam_assume_role with an unknown role", map[string]tftypes.Value{"auth_type": str("iam_assume_role"), "assumable_role": unknownString()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if errs := validateRedshiftConfig(t, tc.set); len(errs) != 0 {
				t.Errorf("config refused: %v", errs[0].Detail)
			}
		})
	}
}
