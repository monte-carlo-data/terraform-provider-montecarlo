// Copyright Monte Carlo AI, Inc.
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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

	sdk "github.com/monte-carlo-data/mc-sdk-go/montecarlo"
)

// Glue and Athena credentials either assume a role in the customer's AWS account
// (`iam_assume_role`, the default) or use the collection agent's own AWS role (`iam`). These pin
// how the provider carries that choice: configurations written before `auth_type` existed keep
// planning clean, a value left out of the configuration is never sent, switching to `iam` does
// not send the old role back, and each mode can be imported. Athena's `catalog` and `workgroup`,
// on Monte Carlo managed and on self-hosted credentials, follow the same rules.

const awsCredentialsID = "5d2e8f1a-7c3b-4e6d-9a0f-1b2c3d4e5f6a"

const exampleRole = "arn:aws:iam::000000000000:role/example-role"

// awsRoleCredentials is one resource that takes `auth_type`.
type awsRoleCredentials struct {
	typeName     string
	newResource  func() resource.Resource
	authAttrs    []string // every attribute that chooses or describes the mode
	iamOut       string   // the API's answer for credentials in `iam` mode
	assumeOut    string   // the API's answer for credentials that assume a role
	assumeFields map[string]string
	iamFields    map[string]string
}

var glueCredentials = awsRoleCredentials{
	typeName:    "montecarlo_glue_credentials",
	newResource: NewGlueCredentialsResource,
	authAttrs:   []string{"auth_type", "assumable_role", "external_id", "aws_region"},
	iamOut: `{"id": "` + awsCredentialsID + `", "connection_type": "glue", "storage_type": "mc_managed",
		"created_time": "2026-12-01T00:00:00Z", "auth_type": "iam", "aws_region": "us-east-1",
		"assumable_role": null, "external_id": null, "ssl_ca_data": null}`,
	assumeOut: `{"id": "` + awsCredentialsID + `", "connection_type": "glue", "storage_type": "mc_managed",
		"created_time": "2026-12-01T00:00:00Z", "auth_type": "iam_assume_role",
		"assumable_role": "` + exampleRole + `", "external_id": "example-external-id", "aws_region": "us-east-1",
		"ssl_ca_data": null}`,
	assumeFields: map[string]string{
		"auth_type": "iam_assume_role", "assumable_role": exampleRole,
		"external_id": "example-external-id", "aws_region": "us-east-1",
	},
	iamFields: map[string]string{"auth_type": "iam", "aws_region": "us-east-1"},
}

var athenaCredentials = awsRoleCredentials{
	typeName:    "montecarlo_athena_credentials",
	newResource: NewAthenaCredentialsResource,
	authAttrs:   []string{"auth_type", "assumable_role", "external_id", "aws_region", "catalog", "workgroup"},
	iamOut: `{"id": "` + awsCredentialsID + `", "connection_type": "athena", "storage_type": "mc_managed",
		"created_time": "2026-12-01T00:00:00Z", "auth_type": "iam", "aws_region": "us-east-1",
		"catalog": "example_catalog", "workgroup": "example-workgroup", "assumable_role": null, "external_id": null}`,
	assumeOut: `{"id": "` + awsCredentialsID + `", "connection_type": "athena", "storage_type": "mc_managed",
		"created_time": "2026-12-01T00:00:00Z", "auth_type": "iam_assume_role",
		"assumable_role": "` + exampleRole + `", "external_id": "example-external-id", "aws_region": "us-east-1",
		"catalog": null, "workgroup": null}`,
	assumeFields: map[string]string{
		"auth_type": "iam_assume_role", "assumable_role": exampleRole,
		"external_id": "example-external-id", "aws_region": "us-east-1",
	},
	iamFields: map[string]string{
		"auth_type": "iam", "aws_region": "us-east-1", "catalog": "example_catalog", "workgroup": "example-workgroup",
	},
}

var awsRoleCredentialResources = []awsRoleCredentials{glueCredentials, athenaCredentials}

func unknownStringValue() tftypes.Value {
	return tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
}

func resourceSchema(t *testing.T, newResource func() resource.Resource) schema.Schema {
	t.Helper()
	var sr resource.SchemaResponse
	newResource().Schema(context.Background(), resource.SchemaRequest{}, &sr)
	if sr.Diagnostics.HasError() {
		t.Fatalf("schema: %v", sr.Diagnostics)
	}
	return sr.Schema
}

func stringAttribute(t *testing.T, s schema.Schema, name string) schema.StringAttribute {
	t.Helper()
	a, ok := s.Attributes[name].(schema.StringAttribute)
	if !ok {
		t.Fatalf("no string attribute %q", name)
	}
	return a
}

// stringValues turns attribute -> string into attribute -> tftypes value.
func stringValues(set map[string]string) map[string]tftypes.Value {
	out := make(map[string]tftypes.Value, len(set))
	for k, v := range set {
		out[k] = str(v)
	}
	return out
}

// Optional and computed: a configuration that leaves the attribute out plans the value already
// in state.
func TestAwsRoleAuthAttributesAreOptionalAndComputed(t *testing.T) {
	for _, rc := range awsRoleCredentialResources {
		t.Run(rc.typeName, func(t *testing.T) {
			s := resourceSchema(t, rc.newResource)
			for _, name := range rc.authAttrs {
				a := stringAttribute(t, s, name)
				if !a.Optional || !a.Computed {
					t.Errorf("%s: Optional=%v Computed=%v, want both", name, a.Optional, a.Computed)
				}
			}
		})
	}
}

// Changing the mode, or any attribute that describes it, plans an in-place update with the
// configured value: no replacement, so the connections using the credentials stay.
func TestChangingAnAwsRoleAuthAttributeUpdatesInPlace(t *testing.T) {
	ctx := context.Background()
	changed := map[string]string{
		"auth_type": "iam", "assumable_role": "arn:aws:iam::000000000000:role/other-role",
		"external_id": "other-external-id", "aws_region": "eu-west-1",
		"catalog": "other_catalog", "workgroup": "other-workgroup",
	}
	for _, rc := range awsRoleCredentialResources {
		s := resourceSchema(t, rc.newResource)
		typ := s.Type().TerraformType(ctx)
		prior := stringValues(rc.assumeFields)
		for k, v := range map[string]string{
			"id": awsCredentialsID, "connection_type": "example", "storage_type": "mc_managed",
			"created_time": "2026-12-01T00:00:00Z",
		} {
			prior[k] = str(v)
		}
		for _, name := range rc.authAttrs {
			t.Run(rc.typeName+"/"+name, func(t *testing.T) {
				config := stringValues(map[string]string{
					"assumable_role": exampleRole, "external_id": "example-external-id", "aws_region": "us-east-1",
				})
				if name == "auth_type" {
					// Switching to iam leaves the role and external id out of the configuration.
					config = map[string]tftypes.Value{"aws_region": str("us-east-1")}
				}
				config[name] = str(changed[name])
				resp := planThroughServer(t, rc.typeName, s, object(typ, prior), object(typ, config))
				if len(resp.RequiresReplace) != 0 {
					t.Errorf("plan requires replacement for %v, want an in-place update", resp.RequiresReplace)
				}
				planned, err := resp.PlannedState.Unmarshal(typ)
				if err != nil {
					t.Fatal(err)
				}
				var vals map[string]tftypes.Value
				if err := planned.As(&vals); err != nil {
					t.Fatal(err)
				}
				if !vals[name].Equal(str(changed[name])) {
					t.Errorf("planned %s = %v, want %q", name, vals[name], changed[name])
				}
				if name == "auth_type" {
					// Unknown is sent as nothing, so the old role does not go back with iam.
					for _, left := range []string{"assumable_role", "external_id"} {
						if vals[left].IsKnown() {
							t.Errorf("planned %s = %v, want unknown so it is not sent", left, vals[left])
						}
					}
				}
			})
		}
	}
}

// The API reads an empty string as an instruction, never as "not set", so a practitioner's
// empty string has to fail at plan time rather than reach it.
func TestAwsRoleAuthAttributesRefuseAnEmptyString(t *testing.T) {
	ctx := context.Background()
	cases := map[string]struct {
		newResource func() resource.Resource
		attrs       []string
	}{
		"montecarlo_glue_credentials":            {NewGlueCredentialsResource, glueCredentials.authAttrs},
		"montecarlo_athena_credentials":          {NewAthenaCredentialsResource, athenaCredentials.authAttrs},
		"montecarlo_self_hosted_aws_credentials": {NewSelfHostedAwsCredentialsResource, []string{"catalog", "workgroup", "assumable_role", "external_id", "aws_region"}},
	}
	for typeName, tc := range cases {
		t.Run(typeName, func(t *testing.T) {
			s := resourceSchema(t, tc.newResource)
			for _, name := range tc.attrs {
				refused := false
				for _, v := range stringAttribute(t, s, name).Validators {
					var resp validator.StringResponse
					v.ValidateString(ctx, validator.StringRequest{Path: path.Root(name), ConfigValue: types.StringValue("")}, &resp)
					refused = refused || resp.Diagnostics.HasError()
				}
				if !refused {
					t.Errorf("%s accepts an empty string", name)
				}
			}
		})
	}
}

// createWith runs Create with plan, where an attribute the configuration leaves out is unknown,
// as Terraform plans an optional, computed attribute on create. It returns the request body and
// the state.
func createWith(t *testing.T, newResource func() resource.Resource, response string, plan map[string]tftypes.Value) (map[string]any, tfsdk.State) {
	t.Helper()
	ctx := context.Background()
	api := &apiRecorder{response: response}
	r, empty := configured(t, newResource, api.client(t))
	typ := empty.Schema.Type().TerraformType(ctx).(tftypes.Object)
	planned := map[string]tftypes.Value{}
	config := map[string]tftypes.Value{}
	for name, at := range typ.AttributeTypes {
		if v, ok := plan[name]; ok {
			planned[name], config[name] = v, v
		} else if empty.Schema.GetAttributes()[name].IsComputed() {
			planned[name] = tftypes.NewValue(at, tftypes.UnknownValue)
		}
	}
	created := resource.CreateResponse{State: empty}
	r.Create(ctx, resource.CreateRequest{
		Plan:   tfsdk.Plan{Schema: empty.Schema, Raw: object(typ, planned)},
		Config: tfsdk.Config{Schema: empty.Schema, Raw: object(typ, config)},
	}, &created)
	if created.Diagnostics.HasError() {
		t.Fatalf("create: %v", created.Diagnostics)
	}
	return api.body, created.State
}

// assertSent checks the body carries exactly want among names, and nothing else of names.
func assertSent(t *testing.T, body map[string]any, names []string, want map[string]string) {
	t.Helper()
	for _, name := range names {
		got, sent := body[name]
		if w, ok := want[name]; ok {
			if got != w {
				t.Errorf("sent %s = %v, want %q", name, got, w)
			}
		} else if sent {
			t.Errorf("sent %s = %v, want it left out", name, got)
		}
	}
}

// assertState checks state holds want among names, and null for every other one of names.
func assertState(t *testing.T, state tfsdk.State, names []string, want map[string]string) {
	t.Helper()
	for _, name := range names {
		got := stateString(t, state, path.Root(name))
		if w, ok := want[name]; ok {
			if got.ValueString() != w {
				t.Errorf("state %s = %s, want %q", name, got, w)
			}
		} else if !got.IsNull() {
			t.Errorf("state %s = %s, want null", name, got)
		}
	}
}

// A configuration written before `auth_type` existed names only the role: it is sent without a
// mode, and the API's default, `iam_assume_role`, lands in state.
func TestCreatingAwsRoleCredentialsWithoutAnAuthTypeAssumesTheRole(t *testing.T) {
	for _, rc := range awsRoleCredentialResources {
		t.Run(rc.typeName, func(t *testing.T) {
			config := map[string]string{"assumable_role": exampleRole, "external_id": "example-external-id", "aws_region": "us-east-1"}
			body, state := createWith(t, rc.newResource, rc.assumeOut, stringValues(config))
			assertSent(t, body, rc.authAttrs, config)
			assertState(t, state, rc.authAttrs, rc.assumeFields)
		})
	}
}

// `iam` is sent with no role and no external id, and the state carries neither.
func TestCreatingAwsRoleCredentialsWithIAMSendsNoRole(t *testing.T) {
	for _, rc := range awsRoleCredentialResources {
		t.Run(rc.typeName, func(t *testing.T) {
			body, state := createWith(t, rc.newResource, rc.iamOut, stringValues(rc.iamFields))
			assertSent(t, body, rc.authAttrs, rc.iamFields)
			assertState(t, state, rc.authAttrs, rc.iamFields)
		})
	}
}

// updateWith runs Update from the state in prior to plan, and returns the request body. An
// attribute the plan holds as unknown is one the configuration leaves out, so the config holds
// null for it, as Terraform's does.
func updateWith(t *testing.T, newResource func() resource.Resource, response string, prior, plan map[string]tftypes.Value) map[string]any {
	t.Helper()
	ctx := context.Background()
	api := &apiRecorder{response: response}
	r, empty := configured(t, newResource, api.client(t))
	typ := empty.Schema.Type().TerraformType(ctx)
	priorVals := map[string]tftypes.Value{"id": str(awsCredentialsID)}
	for k, v := range prior {
		priorVals[k] = v
	}
	planned := map[string]tftypes.Value{"id": str(awsCredentialsID)}
	config := map[string]tftypes.Value{}
	for k, v := range plan {
		planned[k] = v
		if v.IsKnown() {
			config[k] = v
		}
	}
	state := tfsdk.State{Schema: empty.Schema, Raw: object(typ, priorVals)}
	updated := resource.UpdateResponse{State: state}
	r.Update(ctx, resource.UpdateRequest{
		Plan:   tfsdk.Plan{Schema: empty.Schema, Raw: object(typ, planned)},
		Config: tfsdk.Config{Schema: empty.Schema, Raw: object(typ, config)},
		State:  state,
	}, &updated)
	if updated.Diagnostics.HasError() {
		t.Fatalf("update: %v", updated.Diagnostics)
	}
	return api.body
}

// Terraform plans an optional, computed attribute the configuration leaves out as unknown on an
// update. Unknown is sent as nothing, so the API keeps the stored mode, role and overrides.
func TestAnAwsRoleCredentialsUpdateSendsNothingTheConfigurationLeavesOut(t *testing.T) {
	for _, rc := range awsRoleCredentialResources {
		t.Run(rc.typeName, func(t *testing.T) {
			plan := map[string]tftypes.Value{}
			for _, name := range rc.authAttrs {
				plan[name] = unknownStringValue()
			}
			plan["aws_region"] = str("eu-west-1")
			body := updateWith(t, rc.newResource, rc.assumeOut, stringValues(rc.assumeFields), plan)
			assertSent(t, body, rc.authAttrs, map[string]string{"aws_region": "eu-west-1"})
		})
	}
}

// Switching to `iam` sends the mode alone: the API drops the stored role and external id, so the
// ones the configuration no longer names are not sent back alongside it.
func TestAnAwsRoleCredentialsUpdateToIAMSendsTheModeWithoutTheOldRole(t *testing.T) {
	for _, rc := range awsRoleCredentialResources {
		t.Run(rc.typeName, func(t *testing.T) {
			body := updateWith(t, rc.newResource, rc.iamOut, stringValues(rc.assumeFields), map[string]tftypes.Value{
				"auth_type": str("iam"), "assumable_role": unknownStringValue(), "external_id": unknownStringValue(),
			})
			assertSent(t, body, rc.authAttrs, map[string]string{"auth_type": "iam"})
		})
	}
}

// Switching back names the mode and the role together.
func TestAnAwsRoleCredentialsUpdateToAssumeRoleSendsTheRole(t *testing.T) {
	for _, rc := range awsRoleCredentialResources {
		t.Run(rc.typeName, func(t *testing.T) {
			body := updateWith(t, rc.newResource, rc.assumeOut, stringValues(rc.iamFields), map[string]tftypes.Value{
				"auth_type": str("iam_assume_role"), "assumable_role": str(exampleRole),
			})
			assertSent(t, body, rc.authAttrs, map[string]string{"auth_type": "iam_assume_role", "assumable_role": exampleRole})
		})
	}
}

// Import takes the id alone, and the read that follows fills in whichever mode is stored.
func TestAwsRoleCredentialsImportInEachAuthMode(t *testing.T) {
	ctx := context.Background()
	for _, rc := range awsRoleCredentialResources {
		for mode, tc := range map[string]struct {
			response string
			want     map[string]string
		}{
			"iam":             {rc.iamOut, rc.iamFields},
			"iam_assume_role": {rc.assumeOut, rc.assumeFields},
		} {
			t.Run(rc.typeName+"/"+mode, func(t *testing.T) {
				api := &apiRecorder{response: tc.response}
				r, empty := configured(t, rc.newResource, api.client(t))
				imported := resource.ImportStateResponse{State: empty}
				r.(resource.ResourceWithImportState).ImportState(ctx, resource.ImportStateRequest{ID: awsCredentialsID}, &imported)
				if imported.Diagnostics.HasError() {
					t.Fatalf("import: %v", imported.Diagnostics)
				}
				read := resource.ReadResponse{State: imported.State}
				r.Read(ctx, resource.ReadRequest{State: imported.State}, &read)
				if read.Diagnostics.HasError() {
					t.Fatalf("read: %v", read.Diagnostics)
				}
				assertState(t, read.State, rc.authAttrs, tc.want)
			})
		}
	}
}

// planThroughServer plans config against prior through the provider server, proposing the new
// state the way Terraform does: the configured value where there is one, and the prior value for
// a computed attribute the configuration leaves out.
func planThroughServer(t *testing.T, typeName string, s schema.Schema, prior, config tftypes.Value) *tfprotov6.PlanResourceChangeResponse {
	t.Helper()
	ctx := context.Background()
	typ := s.Type().TerraformType(ctx).(tftypes.Object)
	var priorVals, configVals map[string]tftypes.Value
	if err := prior.As(&priorVals); err != nil {
		t.Fatal(err)
	}
	if err := config.As(&configVals); err != nil {
		t.Fatal(err)
	}
	proposedVals := map[string]tftypes.Value{}
	for name := range typ.AttributeTypes {
		if !configVals[name].IsNull() || !s.Attributes[name].IsComputed() {
			proposedVals[name] = configVals[name]
		} else {
			proposedVals[name] = priorVals[name]
		}
	}
	dyn := func(v tftypes.Value) *tfprotov6.DynamicValue {
		d, err := tfprotov6.NewDynamicValue(typ, v)
		if err != nil {
			t.Fatal(err)
		}
		return &d
	}
	srv, err := providerserver.NewProtocol6WithError(New()())()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{}); err != nil {
		t.Fatal(err)
	}
	resp, err := srv.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
		TypeName: typeName, PriorState: dyn(prior), Config: dyn(config),
		ProposedNewState: dyn(tftypes.NewValue(typ, proposedVals)),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range resp.Diagnostics {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatalf("plan: %s: %s", d.Summary, d.Detail)
		}
	}
	return resp
}

// A configuration written before `auth_type` existed, with state written by a provider that did
// not have it either: the refresh reads `iam_assume_role` into state, and the plan that follows
// has no changes.
func TestAnAwsRoleCredentialsConfigurationWithoutAuthTypePlansNoChanges(t *testing.T) {
	ctx := context.Background()
	for _, rc := range awsRoleCredentialResources {
		t.Run(rc.typeName, func(t *testing.T) {
			api := &apiRecorder{response: rc.assumeOut}
			r, empty := configured(t, rc.newResource, api.client(t))
			typ := empty.Schema.Type().TerraformType(ctx)
			config := object(typ, stringValues(map[string]string{
				"assumable_role": exampleRole, "external_id": "example-external-id", "aws_region": "us-east-1",
			}))
			// What an older provider left: the configured values and the computed ones, no mode.
			old := stringValues(map[string]string{
				"id": awsCredentialsID, "connection_type": strings.TrimPrefix(strings.TrimSuffix(rc.typeName, "_credentials"), "montecarlo_"),
				"storage_type": "mc_managed", "created_time": "2026-12-01T00:00:00Z",
				"assumable_role": exampleRole, "external_id": "example-external-id", "aws_region": "us-east-1",
			})
			oldState := tfsdk.State{Schema: empty.Schema, Raw: object(typ, old)}
			read := resource.ReadResponse{State: oldState}
			r.Read(ctx, resource.ReadRequest{State: oldState}, &read)
			if read.Diagnostics.HasError() {
				t.Fatalf("read: %v", read.Diagnostics)
			}
			if got := stateString(t, read.State, path.Root("auth_type")); got.ValueString() != "iam_assume_role" {
				t.Fatalf("refresh read auth_type %s, want iam_assume_role", got)
			}
			resp := planThroughServer(t, rc.typeName, resourceSchema(t, rc.newResource), read.State.Raw, config)
			planned, err := resp.PlannedState.Unmarshal(typ)
			if err != nil {
				t.Fatal(err)
			}
			if !planned.Equal(read.State.Raw) {
				diffs, _ := planned.Diff(read.State.Raw)
				t.Errorf("plan has changes: %v", diffs)
			}
			if len(resp.RequiresReplace) != 0 {
				t.Errorf("plan requires replacement for %v", resp.RequiresReplace)
			}
		})
	}
}

const selfHostedAthenaOut = `{"id": "` + awsCredentialsID + `", "connection_type": "athena",
	"storage_type": "aws_secrets_manager", "created_time": "2026-12-01T00:00:00Z",
	"aws_secret": "example-secret", "catalog": "example_catalog", "workgroup": "example-workgroup",
	"bq_project_id": null, "sql_warehouse_id": null, "aws_region": null, "assumable_role": null, "external_id": null}`

// Self-hosted Athena credentials carry the catalog and workgroup next to the secret reference.
// They are sent when configured, read back into state, and left alone when the configuration
// leaves them out.
func TestSelfHostedAthenaCredentialsCarryCatalogAndWorkgroup(t *testing.T) {
	ctx := context.Background()
	fields := []string{"catalog", "workgroup"}
	want := map[string]string{"catalog": "example_catalog", "workgroup": "example-workgroup"}

	body, state := createWith(t, NewSelfHostedAwsCredentialsResource, selfHostedAthenaOut, stringValues(map[string]string{
		"connection_type": "athena", "aws_secret": "example-secret",
		"catalog": "example_catalog", "workgroup": "example-workgroup",
	}))
	assertSent(t, body, fields, want)
	assertState(t, state, fields, want)

	body = updateWith(t, NewSelfHostedAwsCredentialsResource, selfHostedAthenaOut,
		stringValues(map[string]string{"connection_type": "athena", "aws_secret": "example-secret", "catalog": "example_catalog", "workgroup": "example-workgroup"}),
		map[string]tftypes.Value{
			"connection_type": str("athena"), "aws_secret": str("example-secret-2"),
			"catalog": unknownStringValue(), "workgroup": unknownStringValue(),
		})
	assertSent(t, body, fields, nil)

	api := &apiRecorder{response: selfHostedAthenaOut}
	r, empty := configured(t, NewSelfHostedAwsCredentialsResource, api.client(t))
	imported := resource.ImportStateResponse{State: empty}
	r.(resource.ResourceWithImportState).ImportState(ctx, resource.ImportStateRequest{ID: awsCredentialsID}, &imported)
	if imported.Diagnostics.HasError() {
		t.Fatalf("import: %v", imported.Diagnostics)
	}
	read := resource.ReadResponse{State: imported.State}
	r.Read(ctx, resource.ReadRequest{State: imported.State}, &read)
	if read.Diagnostics.HasError() {
		t.Fatalf("read: %v", read.Diagnostics)
	}
	assertState(t, read.State, fields, want)
}

// The API refuses a connection on `iam` credentials when the deployment has no collection agent
// in an AWS account. The diagnostic carries the API's explanation, not just the status.
func TestAConnectionOnIAMCredentialsWithoutAnAWSAgentShowsWhy(t *testing.T) {
	ctx := context.Background()
	const detail = "auth_type `iam` uses the collection agent's own AWS role, and this deployment has no AWS collection agent."
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"type": "about:blank", "title": "Deployment has no AWS collection agent",
			"status": 409, "code": "aws_iam_requires_agent", "detail": "`+detail+`", "request_id": "example-request"}`)
	}))
	t.Cleanup(srv.Close)
	cfg := sdk.NewConfiguration()
	cfg.Servers = sdk.ServerConfigurations{{URL: srv.URL}}
	cfg.HTTPClient = srv.Client()

	r, empty := configured(t, NewConnectionResource, &clients{api: sdk.NewAPIClient(cfg)})
	typ := empty.Schema.Type().TerraformType(ctx).(tftypes.Object)
	set := map[string]tftypes.Value{
		"name": str("example-glue"), "warehouse_id": str("7a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d"),
		"credentials_id": str(awsCredentialsID),
	}
	planned := map[string]tftypes.Value{}
	for name, at := range typ.AttributeTypes {
		if v, ok := set[name]; ok {
			planned[name] = v
		} else if empty.Schema.GetAttributes()[name].IsComputed() {
			planned[name] = tftypes.NewValue(at, tftypes.UnknownValue)
		}
	}
	created := resource.CreateResponse{State: empty}
	r.Create(ctx, resource.CreateRequest{
		Plan:   tfsdk.Plan{Schema: empty.Schema, Raw: object(typ, planned)},
		Config: tfsdk.Config{Schema: empty.Schema, Raw: object(typ, set)},
	}, &created)
	if !created.Diagnostics.HasError() {
		t.Fatal("create succeeded, want the API's refusal")
	}
	got := created.Diagnostics.Errors()[0].Detail()
	for _, want := range []string{"Deployment has no AWS collection agent", detail} {
		if !strings.Contains(got, want) {
			t.Errorf("diagnostic %q does not say %q", got, want)
		}
	}
}
