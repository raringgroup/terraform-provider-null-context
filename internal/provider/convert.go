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
	"fmt"
	"math/big"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/raringgroup/terraform-provider-null-context/internal/label"
)

// tfToGo converts a Terraform value into plain Go values (nil, string, bool,
// int64/float64, []any, map[string]any) so it can be treated like JSON.
func tfToGo(v tftypes.Value) (any, error) {
	if !v.IsKnown() {
		return nil, fmt.Errorf("value is unknown")
	}
	if v.IsNull() {
		return nil, nil
	}
	t := v.Type()
	switch {
	case t.Is(tftypes.String):
		var s string
		if err := v.As(&s); err != nil {
			return nil, err
		}
		return s, nil
	case t.Is(tftypes.Bool):
		var b bool
		if err := v.As(&b); err != nil {
			return nil, err
		}
		return b, nil
	case t.Is(tftypes.Number):
		f := new(big.Float)
		if err := v.As(&f); err != nil {
			return nil, err
		}
		if i, acc := f.Int64(); acc == big.Exact {
			return i, nil
		}
		fl, _ := f.Float64()
		return fl, nil
	case t.Is(tftypes.List{}), t.Is(tftypes.Set{}), t.Is(tftypes.Tuple{}):
		var vs []tftypes.Value
		if err := v.As(&vs); err != nil {
			return nil, err
		}
		out := make([]any, 0, len(vs))
		for _, e := range vs {
			g, err := tfToGo(e)
			if err != nil {
				return nil, err
			}
			out = append(out, g)
		}
		return out, nil
	case t.Is(tftypes.Map{}), t.Is(tftypes.Object{}):
		var m map[string]tftypes.Value
		if err := v.As(&m); err != nil {
			return nil, err
		}
		out := make(map[string]any, len(m))
		for k, e := range m {
			g, err := tfToGo(e)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", k, err)
			}
			out[k] = g
		}
		return out, nil
	}
	return nil, fmt.Errorf("unsupported type %s", t)
}

func dynToGo(ctx context.Context, d types.Dynamic) (any, error) {
	if d.IsNull() || d.IsUnderlyingValueNull() {
		return nil, nil
	}
	if d.IsUnknown() || d.IsUnderlyingValueUnknown() {
		return nil, fmt.Errorf("value is unknown")
	}
	tv, err := d.UnderlyingValue().ToTerraformValue(ctx)
	if err != nil {
		return nil, err
	}
	return tfToGo(tv)
}

func contextFromAny(v any) (label.Context, error) {
	if v == nil {
		return label.Context{}, nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return label.Context{}, fmt.Errorf("expected an object, got %T", v)
	}
	return label.ContextFromMap(m)
}

var descriptorObjType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"format": types.StringType,
	"labels": types.ListType{ElemType: types.StringType},
}}

// toAttr converts the Go values produced by label.Result.Outputs() into
// framework attr.Values.
func toAttr(ctx context.Context, v any) (attr.Value, error) {
	switch x := v.(type) {
	case nil:
		return types.StringNull(), nil
	case string:
		return types.StringValue(x), nil
	case bool:
		return types.BoolValue(x), nil
	case int64:
		return types.Int64Value(x), nil
	case []string:
		if x == nil {
			x = []string{}
		}
		l, d := types.ListValueFrom(ctx, types.StringType, x)
		return l, diagErr(d)
	case map[string]string:
		if x == nil {
			x = map[string]string{}
		}
		m, d := types.MapValueFrom(ctx, types.StringType, x)
		return m, diagErr(d)
	case []map[string]string:
		if x == nil {
			x = []map[string]string{}
		}
		l, d := types.ListValueFrom(ctx, types.MapType{ElemType: types.StringType}, x)
		return l, diagErr(d)
	case map[string]label.DescriptorFormat:
		elems := make(map[string]attr.Value, len(x))
		for k, df := range x {
			labels, err := toAttr(ctx, append([]string{}, df.Labels...))
			if err != nil {
				return nil, err
			}
			o, d := types.ObjectValue(descriptorObjType.AttrTypes, map[string]attr.Value{
				"format": types.StringValue(df.Format), "labels": labels})
			if err := diagErr(d); err != nil {
				return nil, err
			}
			elems[k] = o
		}
		m, d := types.MapValue(descriptorObjType, elems)
		return m, diagErr(d)
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		ts := make(map[string]attr.Type, len(x))
		vs := make(map[string]attr.Value, len(x))
		for _, k := range keys {
			av, err := toAttr(ctx, x[k])
			if err != nil {
				return nil, fmt.Errorf("%s: %w", k, err)
			}
			ts[k], vs[k] = av.Type(ctx), av
		}
		o, d := types.ObjectValue(ts, vs)
		return o, diagErr(d)
	}
	return nil, fmt.Errorf("cannot convert %T", v)
}

// contextFieldTypes is the attr type of every field of the `self`, `normalized_context` and `legacy`
// objects. Anything not listed is a string. A null field must carry its real type (never a null
// string): consumers such as the module unify `var.id_length_limit == null ? var.context.id_length_limit : ...`
// and a null string there turns the number 0 into the string "0".
var contextFieldTypes = map[string]attr.Type{
	"enabled":            types.BoolType,
	"id_length_limit":    types.NumberType,
	"attributes":         types.ListType{ElemType: types.StringType},
	"label_order":        types.ListType{ElemType: types.StringType},
	"labels_as_tags":     types.SetType{ElemType: types.StringType},
	"tags":               types.MapType{ElemType: types.StringType},
	"additional_tag_map": types.MapType{ElemType: types.StringType},
	"descriptor_formats": types.MapType{ElemType: descriptorObjType},
}

// contextFieldType returns the attr type of one field of the named context output. The module's `legacy`
// output returns label_order as a set of strings; `self` and `normalized_context` return a list.
func contextFieldType(output, field string) attr.Type {
	if output == "legacy" && field == "label_order" {
		return types.SetType{ElemType: types.StringType}
	}
	if t, ok := contextFieldTypes[field]; ok {
		return t
	}
	return types.StringType
}

// typedNull returns a null value of exactly type t.
func typedNull(ctx context.Context, t attr.Type) (attr.Value, error) {
	return t.ValueFromTerraform(ctx, tftypes.NewValue(t.TerraformType(ctx), nil))
}

// toTypedAttr converts a Go value to an attr.Value of exactly type t (nil becomes a typed null).
func toTypedAttr(ctx context.Context, t attr.Type, v any) (attr.Value, error) {
	if v == nil {
		return typedNull(ctx, t)
	}
	switch tt := t.(type) {
	case basetypes.BoolType:
		if b, ok := v.(bool); ok {
			return types.BoolValue(b), nil
		}
	case basetypes.NumberType:
		if i, ok := v.(int64); ok {
			return types.NumberValue(new(big.Float).SetInt64(i)), nil
		}
	case basetypes.StringType:
		if s, ok := v.(string); ok {
			return types.StringValue(s), nil
		}
	case basetypes.ListType, basetypes.SetType:
		if x, ok := v.([]string); ok {
			if x == nil {
				x = []string{}
			}
			if _, isSet := tt.(basetypes.SetType); isSet {
				sv, d := types.SetValueFrom(ctx, types.StringType, x)
				return sv, diagErr(d)
			}
			lv, d := types.ListValueFrom(ctx, types.StringType, x)
			return lv, diagErr(d)
		}
	case basetypes.MapType:
		if _, isDesc := tt.ElementType().(basetypes.ObjectType); isDesc {
			if x, ok := v.(map[string]label.DescriptorFormat); ok {
				return toAttr(ctx, x) // a nil map becomes an empty map of the right type
			}
		} else if x, ok := v.(map[string]string); ok {
			if x == nil {
				x = map[string]string{}
			}
			mv, d := types.MapValueFrom(ctx, types.StringType, x)
			return mv, diagErr(d)
		}
	}
	return nil, fmt.Errorf("cannot convert %T to %s", v, t)
}

// contextObject builds the object for the `self`, `normalized_context` or `legacy` output with the correct
// attr type for every field, including the ones that are null.
func contextObject(ctx context.Context, output string, m map[string]any) (attr.Value, error) {
	ts := make(map[string]attr.Type, len(m))
	vs := make(map[string]attr.Value, len(m))
	for k, v := range m {
		t := contextFieldType(output, k)
		av, err := toTypedAttr(ctx, t, v)
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", output, k, err)
		}
		ts[k], vs[k] = t, av
	}
	o, d := types.ObjectValue(ts, vs)
	return o, diagErr(d)
}

// outputAttrs converts the module outputs to attr.Values; the three context outputs are typed field by field.
func outputAttrs(ctx context.Context, outputs map[string]any) (map[string]attr.Value, error) {
	out := make(map[string]attr.Value, len(outputs))
	for name, v := range outputs {
		var av attr.Value
		var err error
		if dynamicOutputs[name] {
			m, ok := v.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("output %s: expected an object, got %T", name, v)
			}
			av, err = contextObject(ctx, name, m)
		} else {
			av, err = toAttr(ctx, v)
		}
		if err != nil {
			return nil, fmt.Errorf("output %s: %w", name, err)
		}
		out[name] = av
	}
	return out, nil
}
