// ----------------------------------------------------------------------------
//  Copyright 2026 Raring Group LLC
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
// ----------------------------------------------------------------------------

package provider

import (
	"context"
	"sort"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/raringgroup/terraform-provider-null-context/internal/label"
)

// The reference: the types of the `self`, `normalized_context` and `legacy` outputs of the module
// raringgroup/context/null 1.0.0 (read with `terraform output -json`). Two deliberate differences:
// tags, additional_tag_map and descriptor_formats are `map(...)` here, because the module's object
// types depend on their contents (`object({})`, `object({Name=string})`, ...). Terraform accepts
// either wherever the module consumes them (merge, lookup, for expressions). The module's
// normalized_context.label_order is a tuple of strings; here it is a list of strings.
var (
	tfStr     = tftypes.String
	tfStrList = tftypes.List{ElementType: tftypes.String}
	tfStrSet  = tftypes.Set{ElementType: tftypes.String}
	tfStrMap  = tftypes.Map{ElementType: tftypes.String}
	tfDescMap = tftypes.Map{ElementType: tftypes.Object{AttributeTypes: map[string]tftypes.Type{
		"format": tftypes.String, "labels": tftypes.List{ElementType: tftypes.String}}}}

	moduleSelfTypes = map[string]tftypes.Type{
		"additional_tag_map": tfStrMap, "attributes": tfStrList, "delimiter": tfStr, "descriptor_formats": tfDescMap,
		"dns_name_format": tfStr, "domain_name": tfStr, "enabled": tftypes.Bool, "environment": tfStr,
		"id_length_limit": tftypes.Number, "label_key_case": tfStr, "label_order": tfStrList, "label_value_case": tfStr,
		"labels_as_tags": tfStrSet, "name": tfStr, "namespace": tfStr, "project": tfStr, "regex_replace_chars": tfStr,
		"region": tfStr, "stage": tfStr, "tags": tfStrMap, "tenant": tfStr,
	}
)

func without(m map[string]tftypes.Type, drop ...string) map[string]tftypes.Type {
	out := make(map[string]tftypes.Type, len(m))
	for k, v := range m {
		out[k] = v
	}
	for _, k := range drop {
		delete(out, k)
	}
	return out
}

func expectedTypes(output string) map[string]tftypes.Type {
	switch output {
	case "normalized_context":
		return without(moduleSelfTypes, "project", "region")
	case "legacy":
		m := without(moduleSelfTypes, "project", "region", "domain_name", "dns_name_format")
		m["label_order"] = tfStrSet
		return m
	}
	return moduleSelfTypes
}

func keys(m map[string]tftypes.Type) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func computeOutputs(t *testing.T, vars label.Context) map[string]attr.Value {
	t.Helper()
	res, err := label.Compute(label.DefaultContext(), vars)
	if err != nil {
		t.Fatal(err)
	}
	outs, err := outputAttrs(context.Background(), res.Outputs())
	if err != nil {
		t.Fatal(err)
	}
	return outs
}

func str(s string) *string { return &s }

// Every field must have the module's type whether it is set or null, for all three context outputs.
func TestContextOutputs_TypesEqualModule(t *testing.T) {
	ctx := context.Background()
	f := false
	lim := int64(54)
	empty := label.Context{}
	full := label.Context{
		Enabled: &f, Namespace: str("acme"), Tenant: str("t"), Project: str("platform"), Region: str("us-east-1"),
		Environment: str("dev"), Stage: str("rcon"), Name: str("data"), Delimiter: str("_"),
		Attributes: []string{"a"}, Tags: map[string]string{"k": "v"}, AdditionalTagMap: map[string]string{"x": "y"},
		LabelOrder: &[]string{"namespace", "name"}, RegexReplaceChars: str("/[^a-z]/"), IDLengthLimit: &lim,
		LabelKeyCase: str("lower"), LabelValueCase: str("upper"), LabelsAsTags: []string{"name"},
		DescriptorFormats: map[string]label.DescriptorFormat{"d": {Format: "%v", Labels: []string{"name"}}},
		DomainName:        str("example.com"), DNSNameFormat: str("${name}.${domain_name}"),
	}
	for name, vars := range map[string]label.Context{"no inputs": empty, "all inputs": full} {
		outs := computeOutputs(t, vars)
		for _, output := range []string{"self", "normalized_context", "legacy"} {
			want := expectedTypes(output)
			obj, ok := outs[output].(basetypes.ObjectValue)
			if !ok {
				t.Fatalf("%s/%s: want an object, got %T", name, output, outs[output])
			}
			got := obj.AttributeTypes(ctx)
			if len(got) != len(want) {
				t.Errorf("%s/%s: attribute names differ\n got: %v\nwant: %v", name, output, keysOf(got), keys(want))
			}
			for field, wt := range want {
				gt, ok := got[field]
				if !ok {
					t.Errorf("%s/%s: missing attribute %q", name, output, field)
					continue
				}
				if tt := gt.TerraformType(ctx); !tt.Equal(wt) {
					t.Errorf("%s/%s.%s: type is %s, the module has %s", name, output, field, tt, wt)
				}
			}
		}
	}
}

func keysOf(m map[string]attr.Type) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// The reported bug: an unset id_length_limit must be a null *number*, not a null string.
func TestContextOutputs_UnsetIDLengthLimitIsNullNumber(t *testing.T) {
	ctx := context.Background()
	for _, output := range []string{"self", "normalized_context", "legacy"} {
		obj := computeOutputs(t, label.Context{})[output].(basetypes.ObjectValue)
		v, ok := obj.Attributes()["id_length_limit"]
		if !ok {
			t.Fatalf("%s: no id_length_limit", output)
		}
		if got := v.Type(ctx).TerraformType(ctx); !got.Is(tftypes.Number) {
			t.Errorf("%s.id_length_limit: type %s, want number", output, got)
		}
		// self and legacy keep null as "not set"; normalized_context carries the default 0 like the module.
		if output != "normalized_context" && !v.IsNull() {
			t.Errorf("%s.id_length_limit: want null, got %s", output, v)
		}
	}
	// A set limit survives as a number.
	lim := int64(54)
	obj := computeOutputs(t, label.Context{IDLengthLimit: &lim})["self"].(basetypes.ObjectValue)
	tv, err := obj.Attributes()["id_length_limit"].ToTerraformValue(ctx)
	if err != nil || !tv.Type().Is(tftypes.Number) || tv.IsNull() {
		t.Errorf("self.id_length_limit with 54: %v (err %v)", tv, err)
	}
}

// Other null fields keep their real types too (the same defect would hit them).
func TestContextOutputs_NullFieldsAreTyped(t *testing.T) {
	ctx := context.Background()
	obj := computeOutputs(t, label.Context{})["self"].(basetypes.ObjectValue)
	for field, wt := range moduleSelfTypes {
		v := obj.Attributes()[field]
		if tt := v.Type(ctx).TerraformType(ctx); !tt.Equal(wt) {
			t.Errorf("self.%s: type %s, want %s (null=%v)", field, tt, wt, v.IsNull())
		}
	}
}
