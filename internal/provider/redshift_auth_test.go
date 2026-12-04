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
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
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

// Optional and computed, with no replacement: a configuration that leaves the attribute out
// plans the value already in state, which is what keeps a configuration written before these
// attributes existed planning no changes once the provider reads `auth_type = "password"` back.
func TestRedshiftAuthAttributesAreOptionalComputedAndNeverReplace(t *testing.T) {
	ctx := context.Background()
	s := redshiftSchema(t)
	for _, name := range redshiftAuthAttributes {
		a := redshiftStringAttribute(t, s, name)
		if !a.Optional || !a.Computed {
			t.Errorf("%s: Optional=%v Computed=%v, want both", name, a.Optional, a.Computed)
		}
		for _, m := range a.PlanModifiers {
			var resp planmodifier.StringResponse
			m.PlanModifyString(ctx, planmodifier.StringRequest{
				Path:       path.Root(name),
				StateValue: types.StringValue("before"),
				PlanValue:  types.StringValue("after"),
				State:      tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), map[string]tftypes.Value{})},
			}, &resp)
			if resp.RequiresReplace {
				t.Errorf("%s: a change requires replacement, want an in-place update", name)
			}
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

// redshiftUpdate runs Update with plan (the config is the plan, as no secret is involved) and
// returns the request body the API received.
func redshiftUpdate(t *testing.T, response string, plan map[string]tftypes.Value) map[string]any {
	t.Helper()
	ctx := context.Background()
	api := &apiRecorder{response: response}
	r, empty := configured(t, NewRedshiftCredentialsResource, api.client(t))
	typ := empty.Schema.Type().TerraformType(ctx)
	base := map[string]tftypes.Value{
		"id": str("3c6f1d2a-8b4e-4f7a-9c0d-1e2f3a4b5c6d"), "host": str("example.abc123xyz.us-east-1.redshift.amazonaws.com"),
		"port": num(5439), "db_name": str("analytics"),
	}
	for k, v := range plan {
		base[k] = v
	}
	state := tfsdk.State{Schema: empty.Schema, Raw: object(typ, base)}
	updated := resource.UpdateResponse{State: state}
	r.Update(ctx, resource.UpdateRequest{
		Plan:   tfsdk.Plan{Schema: empty.Schema, Raw: object(typ, base)},
		Config: tfsdk.Config{Schema: empty.Schema, Raw: object(typ, base)},
		State:  state,
	}, &updated)
	if updated.Diagnostics.HasError() {
		t.Fatalf("update: %v", updated.Diagnostics)
	}
	return api.body
}

// Terraform plans an optional, computed attribute the configuration leaves out as unknown on an
// update. Unknown is sent as nothing, so the stored value stays: removing an attribute from the
// configuration leaves it as it is, and never clears it with an empty string.
func TestARedshiftUpdateSendsNoAuthAttributeTheConfigurationLeavesOut(t *testing.T) {
	plan := map[string]tftypes.Value{"port": num(5440)}
	for _, name := range redshiftAuthAttributes {
		plan[name] = unknownString()
	}
	body := redshiftUpdate(t, redshiftAssumeRoleOut, plan)
	for _, name := range redshiftAuthAttributes {
		if v, sent := body[name]; sent {
			t.Errorf("update sent %s = %v, want it left out", name, v)
		}
	}
}

// Switching mode sends the new mode alone. The API drops the fields of the mode it leaves, so
// the role the configuration no longer names is not sent back alongside `iam`.
func TestARedshiftUpdateToIAMSendsTheModeWithoutTheOldRole(t *testing.T) {
	body := redshiftUpdate(t, redshiftIAMOut, map[string]tftypes.Value{
		"auth_type":      str("iam"),
		"assumable_role": unknownString(),
		"external_id":    unknownString(),
	})
	if body["auth_type"] != "iam" {
		t.Errorf("update sent auth_type %v, want iam", body["auth_type"])
	}
	for _, name := range []string{"assumable_role", "external_id", "password"} {
		if v, sent := body[name]; sent {
			t.Errorf("update sent %s = %v, want it left out", name, v)
		}
	}
}

// An unchanged external ID is sent as it is, not cleared, and keeps the credentials in place.
func TestARedshiftUpdateSendsAnUnchangedExternalIDAsItIs(t *testing.T) {
	body := redshiftUpdate(t, redshiftAssumeRoleOut, map[string]tftypes.Value{
		"auth_type":      str("iam_assume_role"),
		"assumable_role": str("arn:aws:iam::000000000000:role/example-role"),
		"external_id":    str("example-external-id"),
	})
	if body["external_id"] != "example-external-id" {
		t.Errorf("update sent external_id %v, want the configured one", body["external_id"])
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
	srv, err := providerserver.NewProtocol6WithError(New()())()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{}); err != nil {
		t.Fatal(err)
	}
	resp, err := srv.ValidateResourceConfig(ctx, &tfprotov6.ValidateResourceConfigRequest{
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
