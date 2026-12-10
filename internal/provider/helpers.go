// Copyright Monte Carlo AI, Inc.
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/dynamicplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/float32planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/float64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int32planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/numberplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	sdk "github.com/monte-carlo-data/mc-sdk-go/montecarlo"
)

// The retry helper's timings. Variables rather than constants only so a test exercising the
// retry loop can shrink them and not spend real seconds sleeping; they are unexported, and
// nothing in the provider writes them at runtime. Not user-configurable: the budget is a
// property of how long the API's transient failures last, not a preference.
var (
	transientRetryTimeout  = 5 * time.Minute
	transientRetryInterval = 15 * time.Second

	// retryAfterFloor is the shortest wait retryAfter will honour. `Retry-After: 0` is a legal
	// value — a server truncating a sub-second window produces it — but waiting zero seconds
	// would re-issue the request as fast as the network allows for the whole retry budget.
	retryAfterFloor = 1 * time.Second
)

// withRetryOnTransient retries while the API reports a failure it asked to have retried, up
// to a bounded budget.
//
// Provisioning reaches systems that are not immediately consistent — a freshly created role
// is not usable the instant it exists — so the API reports a transient failure rather than
// pretending. Terraform has no notion of "try again shortly", so the wait happens here.
// Exhausting the budget returns the last error to the caller, as does a Retry-After longer
// than what is left of the budget, without waiting.
//
// The generated code calls this for operations the spec marks as retryable.
func withRetryOnTransient[T any](
	ctx context.Context, call func() (*T, *http.Response, error),
) (*T, error) {
	deadline := time.Now().Add(transientRetryTimeout)
	for {
		out, httpResp, err := call()
		if err == nil {
			return out, nil
		}
		if httpResp == nil || !retryableStatus(httpResp.StatusCode) {
			return nil, err
		}
		remaining := time.Until(deadline)
		// Checked on the raw value: retryAfter turns an over-budget Retry-After into the fixed
		// interval, which the check below would let through.
		if seconds, ok := retryAfterSeconds(httpResp); ok && float64(seconds) > remaining.Seconds() {
			return nil, err
		}
		wait := retryAfter(httpResp)
		// Waiting past the deadline would return the same error having slept for nothing.
		if wait >= remaining {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
}

// retryableStatus reports whether a status means the request was not carried out.
//
// Both of these say so, which is what makes repeating the request safe even for an operation
// that is not idempotent: 503 is Monte Carlo being unable to serve it, and 429 is the request
// being refused before it ran.
//
// 504 is deliberately absent. A gateway timeout leaves the outcome unknown, and creating a
// deployment is not idempotent — it allocates a new one per call and counts each against the
// account's limit — so retrying an ambiguous failure would strand one nothing knows about.
func retryableStatus(status int) bool {
	return status == http.StatusServiceUnavailable || status == http.StatusTooManyRequests
}

// retryAfter is how long to wait before the next attempt.
//
// The API sends `Retry-After` in seconds with a rate limit, so honouring it retries neither
// sooner than Monte Carlo asked nor a fixed interval longer than it needs. A missing or
// unparseable value falls back to the fixed interval, as does a date-form value: the API
// sends seconds, and a wrong guess at a date is worse than the default. The result is always
// within (0, transientRetryTimeout]: a value that would busy-loop the request is floored at
// retryAfterFloor, and a value at or beyond the retry budget — including one that would
// overflow time.Duration's int64 nanosecond range on conversion — falls back to the fixed
// interval instead of being converted at all, so the overflow never happens.
func retryAfter(httpResp *http.Response) time.Duration {
	seconds, ok := retryAfterSeconds(httpResp)
	if !ok || seconds > int(transientRetryTimeout/time.Second) {
		return transientRetryInterval
	}
	if wait := time.Duration(seconds) * time.Second; wait > retryAfterFloor {
		return wait
	}
	return retryAfterFloor
}

// retryAfterSeconds is the response's Retry-After as a whole number of seconds. It reports
// false for a missing, negative or unparseable value, and for the date form, which the API
// does not send.
func retryAfterSeconds(httpResp *http.Response) (int, bool) {
	seconds, err := strconv.Atoi(strings.TrimSpace(httpResp.Header.Get("Retry-After")))
	if err != nil || seconds < 0 {
		return 0, false
	}
	return seconds, true
}

// The status wait's timings. Variables rather than constants only so a test can shrink them;
// nothing in the provider writes them at runtime.
var (
	// statusPollInterval is the wait between two reads of a resource that has not settled.
	statusPollInterval = 10 * time.Second

	// statusTimeoutUnit is the unit waitForStatus counts its timeout in.
	statusTimeoutUnit = time.Second
)

// waitForStatus polls a resource until its status is one of ready or failed, and returns the
// last value it read.
//
// Some resources answer a create before they are usable and settle later. first is the value
// the create returned; if it is already ready, waitForStatus returns it without reading. A
// status in neither list is still settling, so the wait goes on until timeoutSeconds have
// passed; the last sleep is shortened to the time left, and one final read at the deadline
// decides between success and the timeout. A failed status is an error carrying the status
// detail. A read answering 503 or 429 is retried; any other read failure ends the wait with that
// error.
//
// A retried read waits for its Retry-After, floored at retryAfterFloor, or for the fixed retry
// interval when it has none; only this wait's own deadline bounds it. A Retry-After that cannot
// fit the time left ends the wait at once. A retried read at the deadline, with no time left, is
// a timeout whatever its Retry-After. Both errors name the last status and the read's failure as
// text, not as a wrapped error, so they stay readable when reported through apiErr.
//
// Every error comes back with the latest value the wait holds: the failed read for a failed
// status, otherwise the last successful read, or first if no read succeeded. The caller can
// record it in state, so a resource that exists is never lost to a failed wait. That value is
// nil only when first was nil and no read succeeded.
//
// first can be nil, for a create that returned no value: status is never called with it, the
// immediate check is skipped and the wait goes straight to polling. A read that succeeds with a
// nil value ends the wait at once with an error, and the nil is not taken as the latest value.
//
// The generated code calls this for operations the spec marks as settling asynchronously.
func waitForStatus[T any](
	ctx context.Context,
	first *T,
	status func(*T) (value, detail string),
	read func() (*T, *http.Response, error),
	ready, failed []string,
	timeoutSeconds int,
) (*T, error) {
	timeout := time.Duration(timeoutSeconds) * statusTimeoutUnit
	deadline := time.Now().Add(timeout)
	latest := first
	wait := statusPollInterval
	var retriedErr error
	for {
		// status is never handed a nil: a nil first is not checked, and the wait polls for the
		// first real value. Until then the last status is empty.
		var value, detail string
		if latest != nil {
			value, detail = status(latest)
			if slices.Contains(ready, value) {
				return latest, nil
			}
			if slices.Contains(failed, value) {
				return latest, settledErr(value, detail)
			}
		}
		// Only a deadline that has already passed ends the wait. A sleep that would overshoot it
		// is shortened to the time left below, so the resource is read once more at the deadline
		// instead of being reported as timed out unchecked.
		remaining := time.Until(deadline)
		if remaining <= 0 {
			if retriedErr != nil {
				return latest, fmt.Errorf(
					"timed out after %d seconds waiting for status %s; the last status was %q; the last read failed: %s",
					timeoutSeconds, strings.Join(ready, " or "), value, apiErr(retriedErr),
				)
			}
			return latest, fmt.Errorf(
				"timed out after %d seconds waiting for status %s; the last status was %q",
				timeoutSeconds, strings.Join(ready, " or "), value,
			)
		}
		select {
		case <-ctx.Done():
			return latest, ctx.Err()
		case <-time.After(min(wait, remaining)):
		}

		out, httpResp, err := read()
		if err != nil {
			if httpResp == nil || !retryableStatus(httpResp.StatusCode) {
				return latest, err
			}
			retriedErr = err
			wait = transientRetryInterval
			// A deadline that has passed is left to the timeout at the top of the loop, whatever
			// Retry-After says.
			left := time.Until(deadline)
			if seconds, ok := retryAfterSeconds(httpResp); ok && left > 0 {
				// The wait's own deadline bounds Retry-After, not the retry helper's budget. Compare
				// whole seconds before converting, so a huge value cannot overflow time.Duration.
				if float64(seconds) > left.Seconds() {
					return latest, fmt.Errorf(
						"stopped waiting for status %s: retrying the read would outlast the %d-second timeout; the last status was %q; the last read failed: %s",
						strings.Join(ready, " or "), timeoutSeconds, value, apiErr(err),
					)
				}
				wait = max(time.Duration(seconds)*time.Second, retryAfterFloor)
			}
			continue
		}
		if out == nil {
			return latest, errors.New("reading the resource returned no value")
		}
		latest = out
		retriedErr = nil
		wait = statusPollInterval
	}
}

// settledErr is the error for a resource that settled in a failed status.
func settledErr(value, detail string) error {
	if detail == "" {
		return fmt.Errorf("reached status %s", value)
	}
	return fmt.Errorf("reached status %s: %s", value, detail)
}

// planModifierSet is one plan modifier, expressed once per attribute type.
//
// A plan modifier is typed, so attaching one means a switch over every attribute type the
// generated schemas can hold. Taking the set as a parameter keeps that switch in one place
// instead of one copy per modifier, where the copies could drift.
type planModifierSet struct {
	str     planmodifier.String
	boolean planmodifier.Bool
	i32     planmodifier.Int32
	i64     planmodifier.Int64
	f32     planmodifier.Float32
	f64     planmodifier.Float64
	dynamic planmodifier.Dynamic
	number  planmodifier.Number
	list    planmodifier.List
	mapping planmodifier.Map
	set     planmodifier.Set
	object  planmodifier.Object
}

// applyPlanModifier attaches the modifier matching the named attribute's type.
//
// name is exactly "<resource>.<attribute>". The resource half exists only to make the
// diagnostics below read like a schema path — it is discarded before the lookup, which is
// always against the top-level attrs map. A name that is not of that shape, including a
// nested "<resource>.<block>.<attribute>" path, cannot be resolved against that map and is
// rejected outright: silently falling back to the last segment would resolve a nested path
// against a same-named top-level attribute instead of the one actually intended.
//
// An unhandled attribute type, and a planModifierSet with no modifier for the matched type,
// are both reported rather than skipped: skipping either restores the silent behaviour the
// caller attached a modifier to prevent. `consequence` says what that behaviour is, so the
// diagnostic names the effect rather than only the missing case.
func applyPlanModifier(
	attrs map[string]schema.Attribute,
	name string,
	mods planModifierSet,
	consequence string,
	diags *diag.Diagnostics,
) {
	_, attribute, ok := strings.Cut(name, ".")
	if !ok || strings.Contains(attribute, ".") {
		diags.AddError(
			"provider bug",
			fmt.Sprintf("%s is not a resolvable <resource>.<attribute> path; nested paths are not supported. %s", name, consequence),
		)
		return
	}
	switch a := attrs[attribute].(type) {
	case schema.StringAttribute:
		if mods.str == nil {
			missingModifier(name, a, consequence, diags)
			return
		}
		a.PlanModifiers = append(a.PlanModifiers, mods.str)
		attrs[attribute] = a
	case schema.BoolAttribute:
		if mods.boolean == nil {
			missingModifier(name, a, consequence, diags)
			return
		}
		a.PlanModifiers = append(a.PlanModifiers, mods.boolean)
		attrs[attribute] = a
	case schema.Int32Attribute:
		if mods.i32 == nil {
			missingModifier(name, a, consequence, diags)
			return
		}
		a.PlanModifiers = append(a.PlanModifiers, mods.i32)
		attrs[attribute] = a
	case schema.Int64Attribute:
		if mods.i64 == nil {
			missingModifier(name, a, consequence, diags)
			return
		}
		a.PlanModifiers = append(a.PlanModifiers, mods.i64)
		attrs[attribute] = a
	case schema.Float32Attribute:
		if mods.f32 == nil {
			missingModifier(name, a, consequence, diags)
			return
		}
		a.PlanModifiers = append(a.PlanModifiers, mods.f32)
		attrs[attribute] = a
	case schema.Float64Attribute:
		if mods.f64 == nil {
			missingModifier(name, a, consequence, diags)
			return
		}
		a.PlanModifiers = append(a.PlanModifiers, mods.f64)
		attrs[attribute] = a
	case schema.DynamicAttribute:
		if mods.dynamic == nil {
			missingModifier(name, a, consequence, diags)
			return
		}
		a.PlanModifiers = append(a.PlanModifiers, mods.dynamic)
		attrs[attribute] = a
	case schema.NumberAttribute:
		if mods.number == nil {
			missingModifier(name, a, consequence, diags)
			return
		}
		a.PlanModifiers = append(a.PlanModifiers, mods.number)
		attrs[attribute] = a
	case schema.ListAttribute:
		if mods.list == nil {
			missingModifier(name, a, consequence, diags)
			return
		}
		a.PlanModifiers = append(a.PlanModifiers, mods.list)
		attrs[attribute] = a
	case schema.MapAttribute:
		if mods.mapping == nil {
			missingModifier(name, a, consequence, diags)
			return
		}
		a.PlanModifiers = append(a.PlanModifiers, mods.mapping)
		attrs[attribute] = a
	case schema.SetAttribute:
		if mods.set == nil {
			missingModifier(name, a, consequence, diags)
			return
		}
		a.PlanModifiers = append(a.PlanModifiers, mods.set)
		attrs[attribute] = a
	case schema.ObjectAttribute:
		if mods.object == nil {
			missingModifier(name, a, consequence, diags)
			return
		}
		a.PlanModifiers = append(a.PlanModifiers, mods.object)
		attrs[attribute] = a
	case schema.SingleNestedAttribute:
		if mods.object == nil {
			missingModifier(name, a, consequence, diags)
			return
		}
		a.PlanModifiers = append(a.PlanModifiers, mods.object)
		attrs[attribute] = a
	case schema.ListNestedAttribute:
		if mods.list == nil {
			missingModifier(name, a, consequence, diags)
			return
		}
		a.PlanModifiers = append(a.PlanModifiers, mods.list)
		attrs[attribute] = a
	case schema.SetNestedAttribute:
		if mods.set == nil {
			missingModifier(name, a, consequence, diags)
			return
		}
		a.PlanModifiers = append(a.PlanModifiers, mods.set)
		attrs[attribute] = a
	case schema.MapNestedAttribute:
		if mods.mapping == nil {
			missingModifier(name, a, consequence, diags)
			return
		}
		a.PlanModifiers = append(a.PlanModifiers, mods.mapping)
		attrs[attribute] = a
	case nil:
		diags.AddError(
			"provider bug",
			fmt.Sprintf("%s is not in the generated schema. %s", name, consequence),
		)
	default:
		diags.AddError(
			"provider bug",
			fmt.Sprintf("%T has no plan modifier here for %s. %s", a, name, consequence),
		)
	}
}

// missingModifier reports a planModifierSet with no entry for a's type.
//
// A struct literal that omits a field supplies a nil interface there, and appending it would
// attach a nil plan modifier that the framework later dereferences — a provider panic during
// `terraform plan` rather than a diagnostic. Reporting it here keeps the failure inside this
// function, at the same severity as the other cases this switch already guards against.
func missingModifier(name string, a schema.Attribute, consequence string, diags *diag.Diagnostics) {
	diags.AddError(
		"provider bug",
		fmt.Sprintf("%s has no plan modifier configured for %T. %s", name, a, consequence),
	)
}

// requiresReplace marks an attribute so that changing it replaces the resource.
//
// The API accepts some attributes when creating a resource and not when updating it. The
// generated schema comes from tfplugingen, which reads only the create body and so cannot
// know that.
//
// The generated code calls this for every attribute absent from the update body.
func requiresReplace(attrs map[string]schema.Attribute, name string, diags *diag.Diagnostics) {
	applyPlanModifier(attrs, name, planModifierSet{
		str:     stringplanmodifier.RequiresReplace(),
		boolean: boolplanmodifier.RequiresReplace(),
		i32:     int32planmodifier.RequiresReplace(),
		i64:     int64planmodifier.RequiresReplace(),
		f32:     float32planmodifier.RequiresReplace(),
		f64:     float64planmodifier.RequiresReplace(),
		dynamic: dynamicplanmodifier.RequiresReplace(),
		number:  numberplanmodifier.RequiresReplace(),
		list:    listplanmodifier.RequiresReplace(),
		mapping: mapplanmodifier.RequiresReplace(),
		set:     setplanmodifier.RequiresReplace(),
		object:  objectplanmodifier.RequiresReplace(),
	}, "Terraform would report an in-place update the API does not implement, and write a value into state the API never received.", diags)
}

// useNonNullStateForUnknown keeps an attribute's known value in the plan instead of marking
// it unknown.
//
// A computed attribute with no plan modifier is planned as unknown whenever the resource has
// any change at all. That alone is only noise, but a reference to one of them carries the
// unknown into another resource, and an unknown reference that requires replacement destroys
// that resource on an update nothing asked to affect it.
//
// The non-null variant, because the plain `UseStateForUnknown` copies a null prior state into
// the plan. An attribute the API fills in later — an external id it had not minted when the
// row was first read — would then plan as null and apply as a value, which Terraform rejects
// as an inconsistent result. This one leaves a null state unknown.
//
// The generated code calls this for every create-only output, since a value the API returns
// once can never change on an update, and for every response field marked
// `x-mc-terraform-stable-once-set`.
func useNonNullStateForUnknown(attrs map[string]schema.Attribute, name string, diags *diag.Diagnostics) {
	applyPlanModifier(attrs, name, planModifierSet{
		str:     stringplanmodifier.UseNonNullStateForUnknown(),
		boolean: boolplanmodifier.UseNonNullStateForUnknown(),
		i32:     int32planmodifier.UseNonNullStateForUnknown(),
		i64:     int64planmodifier.UseNonNullStateForUnknown(),
		f32:     float32planmodifier.UseNonNullStateForUnknown(),
		f64:     float64planmodifier.UseNonNullStateForUnknown(),
		dynamic: dynamicplanmodifier.UseNonNullStateForUnknown(),
		number:  numberplanmodifier.UseNonNullStateForUnknown(),
		list:    listplanmodifier.UseNonNullStateForUnknown(),
		mapping: mapplanmodifier.UseNonNullStateForUnknown(),
		set:     setplanmodifier.UseNonNullStateForUnknown(),
		object:  objectplanmodifier.UseNonNullStateForUnknown(),
	}, "Terraform would plan the attribute as unknown on every update.", diags)
}

// useStateForUnknown keeps an attribute's prior state value in the plan, including a null one.
//
// The plain variant. The unreturned inputs are the case that matters most: ones the API accepts
// and no response carries.
// State holds null for one of those as soon as the config omits it, and
// `useNonNullStateForUnknown` refuses to copy a null, which leaves the attribute unknown. An
// unknown planned value is what `requiresReplace` reads as a change, so an unreturned attribute
// that requires replacement destroys the resource on any edit until its null is held.
//
// Only safe where the update leaves a null as it is: one that is final, or one the update changes
// only when the config sends a value, which then plans as configured. An attribute the API fills
// in later needs the non-null variant, or the plan says null and the apply says otherwise.
//
// The generated code calls this for every response field marked `x-mc-terraform-stable` or
// `x-mc-terraform-stable-unless-configured`, for every optional returned input the update body
// refuses, and for every optional unreturned input that requires replacement.
func useStateForUnknown(attrs map[string]schema.Attribute, name string, diags *diag.Diagnostics) {
	applyPlanModifier(attrs, name, planModifierSet{
		str:     stringplanmodifier.UseStateForUnknown(),
		boolean: boolplanmodifier.UseStateForUnknown(),
		i32:     int32planmodifier.UseStateForUnknown(),
		i64:     int64planmodifier.UseStateForUnknown(),
		f32:     float32planmodifier.UseStateForUnknown(),
		f64:     float64planmodifier.UseStateForUnknown(),
		dynamic: dynamicplanmodifier.UseStateForUnknown(),
		number:  numberplanmodifier.UseStateForUnknown(),
		list:    listplanmodifier.UseStateForUnknown(),
		mapping: mapplanmodifier.UseStateForUnknown(),
		set:     setplanmodifier.UseStateForUnknown(),
		object:  objectplanmodifier.UseStateForUnknown(),
	}, "Terraform would plan the attribute as unknown on every update, and replace the resource when it also requires replacement.", diags)
}

// useStateUnlessChanged keeps an attribute's prior state value in the plan, including a null one,
// unless the update changes one of the named sibling attributes. Then it leaves the attribute
// unknown, because the API may set it as a result.
//
// A connection's `etl_container_id` is the case: adding `etl` to a Snowflake connection's
// `job_types` creates an ETL container, and removing it clears the id again. Any other update
// leaves the id as it is, null included, so a rename must not plan it unknown.
//
// A sibling changes when its planned value is known and differs from state, or when it is
// configured and still unknown. A sibling the config omits and the plan leaves unknown is not
// sent, so it does not change.
//
// The generated code calls this for every response field marked `x-mc-terraform-stable-unless`,
// with the siblings the marker names.
func useStateUnlessChanged(attrs map[string]schema.Attribute, name string, siblings []string, diags *diag.Diagnostics) {
	const consequence = "Terraform would plan the attribute as unknown on every update, and replace the resource when it also requires replacement."
	m := stateUnlessChanged{siblings: siblings}
	before := diags.ErrorsCount()
	applyPlanModifier(attrs, name, planModifierSet{
		str: m, boolean: m, i32: m, i64: m, f32: m, f64: m, dynamic: m, number: m,
		list: m, mapping: m, set: m, object: m,
	}, consequence, diags)
	if diags.ErrorsCount() > before {
		return
	}
	if len(siblings) == 0 {
		diags.AddError("provider bug", fmt.Sprintf("%s names no sibling attributes. %s", name, consequence))
	}
	_, attribute, _ := strings.Cut(name, ".")
	for _, sibling := range siblings {
		if _, ok := attrs[sibling]; !ok || sibling == attribute {
			diags.AddError(
				"provider bug",
				fmt.Sprintf("%s names %q, which is not another attribute in the generated schema. %s", name, sibling, consequence),
			)
		}
	}
}

// stateUnlessChanged is the plan modifier useStateUnlessChanged attaches, for every attribute type.
type stateUnlessChanged struct{ siblings []string }

func (m stateUnlessChanged) Description(context.Context) string {
	return fmt.Sprintf("The value of this attribute in state will not change unless %s changes.", strings.Join(m.siblings, " or "))
}

func (m stateUnlessChanged) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

// keep reports whether to plan the state value. Only an update's unknown plan value is replaced:
// a create has no state, and a known value is already settled by the config.
func (m stateUnlessChanged) keep(state tfsdk.State, plan tfsdk.Plan, config tfsdk.Config, planned attr.Value, diags *diag.Diagnostics) bool {
	if state.Raw.IsNull() || !planned.IsUnknown() {
		return false
	}
	for _, sibling := range m.siblings {
		at := tftypes.NewAttributePath().WithAttributeName(sibling)
		prior, errState := rawAttribute(state.Raw, at)
		next, errPlan := rawAttribute(plan.Raw, at)
		configured, errConfig := rawAttribute(config.Raw, at)
		if err := errors.Join(errState, errPlan, errConfig); err != nil {
			diags.AddError("provider bug", fmt.Sprintf("reading %s: %s", sibling, err))
			return false
		}
		if next.IsFullyKnown() {
			if !next.Equal(prior) {
				return false
			}
		} else if !configured.IsNull() {
			return false
		}
	}
	return true
}

// rawAttribute is the value of a top-level attribute of a whole-resource value.
func rawAttribute(v tftypes.Value, at *tftypes.AttributePath) (tftypes.Value, error) {
	got, _, err := tftypes.WalkAttributePath(v, at)
	if err != nil {
		return tftypes.Value{}, err
	}
	value, ok := got.(tftypes.Value)
	if !ok {
		return tftypes.Value{}, fmt.Errorf("%s is a %T, not a value", at, got)
	}
	return value, nil
}

func (m stateUnlessChanged) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if m.keep(req.State, req.Plan, req.Config, req.PlanValue, &resp.Diagnostics) {
		resp.PlanValue = req.StateValue
	}
}

func (m stateUnlessChanged) PlanModifyBool(_ context.Context, req planmodifier.BoolRequest, resp *planmodifier.BoolResponse) {
	if m.keep(req.State, req.Plan, req.Config, req.PlanValue, &resp.Diagnostics) {
		resp.PlanValue = req.StateValue
	}
}

func (m stateUnlessChanged) PlanModifyInt32(_ context.Context, req planmodifier.Int32Request, resp *planmodifier.Int32Response) {
	if m.keep(req.State, req.Plan, req.Config, req.PlanValue, &resp.Diagnostics) {
		resp.PlanValue = req.StateValue
	}
}

func (m stateUnlessChanged) PlanModifyInt64(_ context.Context, req planmodifier.Int64Request, resp *planmodifier.Int64Response) {
	if m.keep(req.State, req.Plan, req.Config, req.PlanValue, &resp.Diagnostics) {
		resp.PlanValue = req.StateValue
	}
}

func (m stateUnlessChanged) PlanModifyFloat32(_ context.Context, req planmodifier.Float32Request, resp *planmodifier.Float32Response) {
	if m.keep(req.State, req.Plan, req.Config, req.PlanValue, &resp.Diagnostics) {
		resp.PlanValue = req.StateValue
	}
}

func (m stateUnlessChanged) PlanModifyFloat64(_ context.Context, req planmodifier.Float64Request, resp *planmodifier.Float64Response) {
	if m.keep(req.State, req.Plan, req.Config, req.PlanValue, &resp.Diagnostics) {
		resp.PlanValue = req.StateValue
	}
}

func (m stateUnlessChanged) PlanModifyDynamic(_ context.Context, req planmodifier.DynamicRequest, resp *planmodifier.DynamicResponse) {
	if m.keep(req.State, req.Plan, req.Config, req.PlanValue, &resp.Diagnostics) {
		resp.PlanValue = req.StateValue
	}
}

func (m stateUnlessChanged) PlanModifyNumber(_ context.Context, req planmodifier.NumberRequest, resp *planmodifier.NumberResponse) {
	if m.keep(req.State, req.Plan, req.Config, req.PlanValue, &resp.Diagnostics) {
		resp.PlanValue = req.StateValue
	}
}

func (m stateUnlessChanged) PlanModifyList(_ context.Context, req planmodifier.ListRequest, resp *planmodifier.ListResponse) {
	if m.keep(req.State, req.Plan, req.Config, req.PlanValue, &resp.Diagnostics) {
		resp.PlanValue = req.StateValue
	}
}

func (m stateUnlessChanged) PlanModifyMap(_ context.Context, req planmodifier.MapRequest, resp *planmodifier.MapResponse) {
	if m.keep(req.State, req.Plan, req.Config, req.PlanValue, &resp.Diagnostics) {
		resp.PlanValue = req.StateValue
	}
}

func (m stateUnlessChanged) PlanModifySet(_ context.Context, req planmodifier.SetRequest, resp *planmodifier.SetResponse) {
	if m.keep(req.State, req.Plan, req.Config, req.PlanValue, &resp.Diagnostics) {
		resp.PlanValue = req.StateValue
	}
}

func (m stateUnlessChanged) PlanModifyObject(_ context.Context, req planmodifier.ObjectRequest, resp *planmodifier.ObjectResponse) {
	if m.keep(req.State, req.Plan, req.Config, req.PlanValue, &resp.Diagnostics) {
		resp.PlanValue = req.StateValue
	}
}

// clearOnNull plans an attribute as null on any update whose configuration leaves it out, so
// dropping a value that state holds clears it.
//
// The API clears some optional fields only when an update sends null for them; leaving the field
// out of the request keeps what is stored. Terraform plans an Optional + Computed attribute that
// the configuration omits as the value state holds, so removing such an attribute from the
// configuration would plan no change, and the update would never send the null. This modifier
// makes the plan show the clear, and the generated update sends the null when the plan is null
// and state is not.
//
// It also plans a clear for a value state holds that the configuration never set, such as one
// brought in by an import or set outside Terraform: an Optional + Computed attribute cannot tell
// that apart from a removal. Setting the value in the configuration, or `ignore_changes`, keeps
// it. On a create state holds nothing, and on a destroy nothing is planned, so both are left
// alone. An unknown configuration value is a reference not yet resolved, not a removal.
//
// An update plans null as well when state holds null and the configuration leaves the attribute
// out. When another attribute changes, the framework marks every computed attribute the
// configuration leaves out as unknown, and the plan would show "(known after apply)" for a value
// that stays null: the API stores a marked field only when a request sets it. The update sends
// nothing for it, since the plan and state are both null. One case does not hold: a value set
// outside Terraform after the last refresh, applied with `-refresh=false` or in the gap between
// refresh and apply. The API returns that value, and Terraform reports an inconsistent result
// until a refresh brings it into state, after which the next plan clears it.
//
// The generated code calls this for every response field marked
// `x-mc-terraform-clear-on-null`.
func clearOnNull(attrs map[string]schema.Attribute, name string, diags *diag.Diagnostics) {
	m := clearedOnNull{}
	applyPlanModifier(attrs, name, planModifierSet{
		str: m, boolean: m, i32: m, i64: m, f32: m, f64: m, dynamic: m, number: m,
		list: m, mapping: m, set: m, object: m,
	}, "Terraform would keep a value the configuration no longer sets, and the update would never clear it.", diags)
}

// clearedOnNull is the plan modifier clearOnNull attaches, for every attribute type.
type clearedOnNull struct{}

func (m clearedOnNull) Description(context.Context) string {
	return "Removing this attribute from the configuration clears its value."
}

func (m clearedOnNull) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

// cleared reports whether an update leaves the attribute out of the configuration, so it plans
// null: either it drops a value state holds, or state holds null and the value stays null.
func cleared(state tfsdk.State, plan tfsdk.Plan, configured attr.Value) bool {
	if state.Raw.IsNull() || plan.Raw.IsNull() {
		return false
	}
	return configured.IsNull()
}

func (m clearedOnNull) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if cleared(req.State, req.Plan, req.ConfigValue) {
		resp.PlanValue = types.StringNull()
	}
}

func (m clearedOnNull) PlanModifyBool(_ context.Context, req planmodifier.BoolRequest, resp *planmodifier.BoolResponse) {
	if cleared(req.State, req.Plan, req.ConfigValue) {
		resp.PlanValue = types.BoolNull()
	}
}

func (m clearedOnNull) PlanModifyInt32(_ context.Context, req planmodifier.Int32Request, resp *planmodifier.Int32Response) {
	if cleared(req.State, req.Plan, req.ConfigValue) {
		resp.PlanValue = types.Int32Null()
	}
}

func (m clearedOnNull) PlanModifyInt64(_ context.Context, req planmodifier.Int64Request, resp *planmodifier.Int64Response) {
	if cleared(req.State, req.Plan, req.ConfigValue) {
		resp.PlanValue = types.Int64Null()
	}
}

func (m clearedOnNull) PlanModifyFloat32(_ context.Context, req planmodifier.Float32Request, resp *planmodifier.Float32Response) {
	if cleared(req.State, req.Plan, req.ConfigValue) {
		resp.PlanValue = types.Float32Null()
	}
}

func (m clearedOnNull) PlanModifyFloat64(_ context.Context, req planmodifier.Float64Request, resp *planmodifier.Float64Response) {
	if cleared(req.State, req.Plan, req.ConfigValue) {
		resp.PlanValue = types.Float64Null()
	}
}

func (m clearedOnNull) PlanModifyDynamic(_ context.Context, req planmodifier.DynamicRequest, resp *planmodifier.DynamicResponse) {
	if cleared(req.State, req.Plan, req.ConfigValue) {
		resp.PlanValue = types.DynamicNull()
	}
}

func (m clearedOnNull) PlanModifyNumber(_ context.Context, req planmodifier.NumberRequest, resp *planmodifier.NumberResponse) {
	if cleared(req.State, req.Plan, req.ConfigValue) {
		resp.PlanValue = types.NumberNull()
	}
}

func (m clearedOnNull) PlanModifyList(ctx context.Context, req planmodifier.ListRequest, resp *planmodifier.ListResponse) {
	if cleared(req.State, req.Plan, req.ConfigValue) {
		resp.PlanValue = types.ListNull(req.PlanValue.ElementType(ctx))
	}
}

func (m clearedOnNull) PlanModifyMap(ctx context.Context, req planmodifier.MapRequest, resp *planmodifier.MapResponse) {
	if cleared(req.State, req.Plan, req.ConfigValue) {
		resp.PlanValue = types.MapNull(req.PlanValue.ElementType(ctx))
	}
}

func (m clearedOnNull) PlanModifySet(ctx context.Context, req planmodifier.SetRequest, resp *planmodifier.SetResponse) {
	if cleared(req.State, req.Plan, req.ConfigValue) {
		resp.PlanValue = types.SetNull(req.PlanValue.ElementType(ctx))
	}
}

func (m clearedOnNull) PlanModifyObject(ctx context.Context, req planmodifier.ObjectRequest, resp *planmodifier.ObjectResponse) {
	if cleared(req.State, req.Plan, req.ConfigValue) {
		resp.PlanValue = types.ObjectNull(req.PlanValue.AttributeTypes(ctx))
	}
}

// requiresReplaceIfConfigured replaces the resource when the config changes the attribute, and
// not when the attribute is left out of the config and the API changes it.
//
// The partner of useStateUnlessChanged. When a sibling changes, the attribute plans unknown, and
// requiresReplace would read that unknown as a change. The create body accepts the attribute and
// the update body does not, so a value the config sets still has to replace.
//
// The generated code calls this, in place of requiresReplace, for every attribute marked
// `x-mc-terraform-stable-unless` that the update body does not accept.
func requiresReplaceIfConfigured(attrs map[string]schema.Attribute, name string, diags *diag.Diagnostics) {
	const description = "If the configured value of this attribute changes, Terraform will destroy and recreate the resource."
	applyPlanModifier(attrs, name, planModifierSet{
		str: stringplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = !req.ConfigValue.IsNull()
		}, description, description),
		boolean: boolplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.BoolRequest, resp *boolplanmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = !req.ConfigValue.IsNull()
		}, description, description),
		i32: int32planmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.Int32Request, resp *int32planmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = !req.ConfigValue.IsNull()
		}, description, description),
		i64: int64planmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.Int64Request, resp *int64planmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = !req.ConfigValue.IsNull()
		}, description, description),
		f32: float32planmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.Float32Request, resp *float32planmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = !req.ConfigValue.IsNull()
		}, description, description),
		f64: float64planmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.Float64Request, resp *float64planmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = !req.ConfigValue.IsNull()
		}, description, description),
		dynamic: dynamicplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.DynamicRequest, resp *dynamicplanmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = !req.ConfigValue.IsNull()
		}, description, description),
		number: numberplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.NumberRequest, resp *numberplanmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = !req.ConfigValue.IsNull()
		}, description, description),
		list: listplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.ListRequest, resp *listplanmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = !req.ConfigValue.IsNull()
		}, description, description),
		mapping: mapplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.MapRequest, resp *mapplanmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = !req.ConfigValue.IsNull()
		}, description, description),
		set: setplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.SetRequest, resp *setplanmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = !req.ConfigValue.IsNull()
		}, description, description),
		object: objectplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.ObjectRequest, resp *objectplanmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = !req.ConfigValue.IsNull()
		}, description, description),
	}, "Terraform would report an in-place update the API does not implement, and write a value into state the API never received.", diags)
}

// writeOnlyConsequence ends every writeOnly error: what a secret left unmarked costs.
const writeOnlyConsequence = "Terraform would store the secret in state and in plan files."

// writeOnly marks an attribute write-only, so Terraform never stores its value in state or plan.
// tfplugingen's code spec cannot express write-only, so the generated code calls this for every
// secret input.
//
// name is "<resource>.<path>", with nested paths dotted:
// "azure_collection_agent.service_principal.client_secret_wo". A path that does not resolve, a
// leaf that is not a string or map, or a Computed leaf, is an error rather than a skip.
func writeOnly(attrs map[string]schema.Attribute, name string, diags *diag.Diagnostics) {
	_, path, ok := strings.Cut(name, ".")
	if !ok {
		diags.AddError(
			"provider bug",
			fmt.Sprintf("%s is not a resolvable <resource>.<attribute> path. %s", name, writeOnlyConsequence),
		)
		return
	}
	segments := strings.Split(path, ".")
	for _, head := range segments[:len(segments)-1] {
		switch parent := attrs[head].(type) {
		case schema.SingleNestedAttribute:
			attrs = parent.Attributes
		case nil:
			diags.AddError(
				"provider bug",
				fmt.Sprintf("%s is not in the generated schema: it has no %q. %s", name, head, writeOnlyConsequence),
			)
			return
		default:
			diags.AddError(
				"provider bug",
				fmt.Sprintf("%s descends through %q, a %T rather than a single nested attribute. %s", name, head, parent, writeOnlyConsequence),
			)
			return
		}
	}
	markWriteOnlyLeaf(attrs, segments[len(segments)-1], name, diags)
}

// markWriteOnlyLeaf sets WriteOnly on the named leaf. The nested maps walked to reach it are
// shared with the schema, so only this leaf copy needs writing back.
func markWriteOnlyLeaf(attrs map[string]schema.Attribute, head string, name string, diags *diag.Diagnostics) {
	switch a := attrs[head].(type) {
	case schema.StringAttribute:
		if a.Computed {
			diags.AddError(
				"provider bug",
				fmt.Sprintf("%s is Computed, and a write-only attribute cannot be. %s", name, writeOnlyConsequence),
			)
			return
		}
		a.WriteOnly = true
		attrs[head] = a
	case schema.MapAttribute:
		if a.Computed {
			diags.AddError(
				"provider bug",
				fmt.Sprintf("%s is Computed, and a write-only attribute cannot be. %s", name, writeOnlyConsequence),
			)
			return
		}
		a.WriteOnly = true
		attrs[head] = a
	case nil:
		diags.AddError(
			"provider bug",
			fmt.Sprintf("%s is not in the generated schema. %s", name, writeOnlyConsequence),
		)
	default:
		diags.AddError(
			"provider bug",
			fmt.Sprintf("%T is not a type a secret takes, so %s cannot be marked write-only here. %s", a, name, writeOnlyConsequence),
		)
	}
}

// mapOfStrings converts a Terraform string map, treating null and unknown as absent.
//
// Known limitation: a known map containing a null or unknown element fails ElementsAs, and
// this signature has nowhere to report that — unlike its four siblings, which all take a
// *diag.Diagnostics. Reporting it needs that parameter, which needs a paired api-codegen
// template change; until then, an error here returns nil so the generated caller's `!= nil`
// guard omits the field instead of sending an empty collection that clears it. This is a
// known limitation with the signature as it stands, not an oversight.
func mapOfStrings(ctx context.Context, m types.Map) map[string]string {
	if m.IsNull() || m.IsUnknown() {
		return nil
	}
	out := make(map[string]string, len(m.Elements()))
	if diags := m.ElementsAs(ctx, &out, false); diags.HasError() {
		return nil
	}
	return out
}

// listOfStrings converts a Terraform string list, treating null and unknown as absent.
//
// Known limitation: see mapOfStrings — the same signature constraint applies here.
func listOfStrings(ctx context.Context, l types.List) []string {
	if l.IsNull() || l.IsUnknown() {
		return nil
	}
	out := make([]string, 0, len(l.Elements()))
	if diags := l.ElementsAs(ctx, &out, false); diags.HasError() {
		return nil
	}
	return out
}

// stringMap converts a map of strings the API returned into a Terraform map attribute value.
//
// The reverse of mapOfStrings. It is total: a nil map is an empty known map, and every string
// is a valid element, so nothing here can fail. The generated model literal needs one
// expression per field, and types.MapValueFrom returns a (value, diags) pair, so this is what
// the generated Read calls for a map-typed response field.
func stringMap(m map[string]string) types.Map {
	elems := make(map[string]attr.Value, len(m))
	for k, v := range m {
		elems[k] = types.StringValue(v)
	}
	return types.MapValueMust(types.StringType, elems)
}

// stringList converts a list of strings the API returned into a Terraform list attribute value.
//
// The reverse of listOfStrings; see stringMap for why it is total and why it exists.
func stringList(l []string) types.List {
	elems := make([]attr.Value, 0, len(l))
	for _, v := range l {
		elems = append(elems, types.StringValue(v))
	}
	return types.ListValueMust(types.StringType, elems)
}

// apiErr renders an API failure using the decoded problem's named fields, falling back to the
// client's error when the SDK decoded no model.
//
// The client's error reports the status and at most one message, never a field. Naming the
// fields — rather than forwarding the whole body — also bounds what a diagnostic can ever show:
// an unnamed problem member added on the server side does not reach a customer's screen just
// because it showed up in the response. Without this a plan failure reads as "400 Bad Request"
// with no indication of which attribute was at fault.
func apiErr(err error) string {
	var e *sdk.GenericOpenAPIError
	if !errors.As(err, &e) {
		return err.Error()
	}
	problem, ok := e.Model().(sdk.ProblemOut)
	if !ok {
		// No problem document, e.g. a gateway rejection: the client's error already carries the
		// status and the body's message.
		return e.Error()
	}
	msg := fmt.Sprintf("%s: %s (request %s)", problem.Title, problem.Detail, problem.RequestId)
	for _, fieldErr := range problem.Errors {
		msg += fmt.Sprintf("; %s: %s", strings.Join(fieldErr.Field, "."), fieldErr.Message)
	}
	return msg
}
