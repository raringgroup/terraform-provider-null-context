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

package provider_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/raringgroup/terraform-provider-null-context/internal/provider"
)

var factories = map[string]func() (tfprotov6.ProviderServer, error){
	"null-context": providerserver.NewProtocol6WithError(provider.New("test")()),
}

// These tests drive a real Terraform CLI. They are skipped when none is available.
func requireTerraform(t *testing.T) {
	t.Helper()
	if os.Getenv("TF_ACC_TERRAFORM_PATH") != "" {
		return
	}
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("terraform CLI not found; set TF_ACC_TERRAFORM_PATH")
	}
}

const defaultsConfig = `
provider "null-context" {
  namespace   = "Acme"
  environment = "dev"
  stage       = "app"
  tags        = { Owner = "platform" }
}

data "null-context" "root" {}

data "null-context" "vpc" {
  context = data.null-context.root.self
  name    = "My VPC"
  tags    = { Tier = "net" }
}

data "null-context" "sg" {
  context    = data.null-context.vpc.self
  attributes = ["sg"]
}

data "null-context" "limited" {
  context         = data.null-context.root.self
  name            = "a-rather-long-component-name"
  id_length_limit = 20
}
`

func TestDataSource_ProviderDefaultsAndChaining(t *testing.T) {
	requireTerraform(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{
			Config: defaultsConfig,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.null-context.root", "id", "acme-dev-app"),
				resource.TestCheckResourceAttr("data.null-context.vpc", "id", "acme-dev-app-myvpc"),
				resource.TestCheckResourceAttr("data.null-context.vpc", "name", "myvpc"), // normalized, not "My VPC"
				resource.TestCheckResourceAttr("data.null-context.vpc", "tags.Owner", "platform"),
				resource.TestCheckResourceAttr("data.null-context.vpc", "tags.Tier", "net"),
				resource.TestCheckResourceAttr("data.null-context.vpc", "tags.Name", "acme-dev-app-myvpc"),
				resource.TestCheckResourceAttr("data.null-context.sg", "id", "acme-dev-app-myvpc-sg"),
				resource.TestCheckResourceAttr("data.null-context.limited", "id", "acme-dev-app-a-c1b3a"),
				resource.TestCheckResourceAttr("data.null-context.limited", "id_full", "acme-dev-app-a-rather-long-component-name"),
			),
		}},
	})
}

func TestDataSource_ExplicitContextReplacesProviderDefaults(t *testing.T) {
	requireTerraform(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{
			Config: `
provider "null-context" { namespace = "ignored" }
data "null-context" "x" {
  context = { enabled = true, namespace = "acme", environment = null, stage = null, name = null, delimiter = null,
              attributes = [], tags = {}, additional_tag_map = {}, regex_replace_chars = null, label_order = [],
              id_length_limit = null, label_key_case = null, label_value_case = null, descriptor_formats = {},
              domain_name = null, dns_name_format = null, labels_as_tags = ["unset"] }
  name = "svc"
}`,
			Check: resource.TestCheckResourceAttr("data.null-context.x", "id", "acme-svc"),
		}},
	})
}

func TestDataSource_DisabledBlanksIDAndTags(t *testing.T) {
	requireTerraform(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{
			Config: `
data "null-context" "x" {
  enabled   = false
  namespace = "a"
  name      = "b"
}`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.null-context.x", "id", ""),
				resource.TestCheckResourceAttr("data.null-context.x", "tags.%", "0"),
			),
		}},
	})
}

func TestDataSource_InvalidInputIsAnError(t *testing.T) {
	requireTerraform(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{
			Config: `
data "null-context" "x" {
  name           = "b"
  label_key_case = "foo"
}`,
			ExpectError: regexp.MustCompile("Allowed values"),
		}},
	})
}

func TestFunction_Label(t *testing.T) {
	requireTerraform(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		Steps: []resource.TestStep{{
			Config: `
locals {
  root  = provider::null-context::label(null, { namespace = "acme", name = "a" })
  child = provider::null-context::label(local.root.self, { attributes = ["x"] })
}
output "root_id"  { value = local.root.id }
output "child_id" { value = local.child.id }
output "child_name_tag" { value = local.child.tags["Name"] }`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckOutput("root_id", "acme-a"),
				resource.TestCheckOutput("child_id", "acme-a-x"),
				resource.TestCheckOutput("child_name_tag", "acme-a-x"),
			),
		}},
	})
}

// ---- typed context: `self` must be usable as `context` by modules ----
//
// terraform-plugin-testing does not install modules, so these tests build the real provider binary and
// drive the Terraform CLI themselves (the same way tools/vectors/check_provider.py does).

var (
	buildOnce sync.Once
	buildDir  string
	buildErr  error
)

func terraformPath() string {
	if p := os.Getenv("TF_ACC_TERRAFORM_PATH"); p != "" {
		return p
	}
	p, _ := exec.LookPath("terraform")
	return p
}

func terraformAtLeast(t *testing.T, major, minor int) bool {
	t.Helper()
	out, err := exec.Command(terraformPath(), "version", "-json").Output()
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Version string `json:"terraform_version"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatal(err)
	}
	parts := strings.SplitN(v.Version, ".", 3)
	ma, _ := strconv.Atoi(parts[0])
	mi, _ := strconv.Atoi(parts[1])
	return ma > major || (ma == major && mi >= minor)
}

// builtProvider compiles the provider once per test run and returns the directory holding the binary.
func builtProvider(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		buildDir, buildErr = os.MkdirTemp("", "null-context-provider-")
		if buildErr != nil {
			return
		}
		cmd := exec.Command("go", "build", "-o", filepath.Join(buildDir, "terraform-provider-null-context"), "../..")
		if out, err := cmd.CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("go build: %v\n%s", err, out)
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return buildDir
}

// applyConfig runs init and apply for cfg with the freshly built provider (dev_overrides in a throw-away
// CLI config; nothing global is touched) and returns the outputs as strings.
func applyConfig(t *testing.T, cfg string) map[string]string {
	t.Helper()
	requireTerraform(t)
	work := t.TempDir()
	rc := filepath.Join(work, "tfrc")
	rcBody := fmt.Sprintf("provider_installation {\n  dev_overrides { %q = %q }\n  direct {}\n}\n",
		"registry.terraform.io/raringgroup/null-context", builtProvider(t))
	if err := os.WriteFile(rc, []byte(rcBody), 0o600); err != nil {
		t.Fatal(err)
	}
	full := "terraform {\n  required_providers { null-context = { source = \"raringgroup/null-context\" } }\n}\n" + cfg
	if err := os.WriteFile(filepath.Join(work, "main.tf"), []byte(full), 0o600); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "TF_CLI_CONFIG_FILE="+rc, "TF_IN_AUTOMATION=1", "TF_INPUT=0")
	run := func(args ...string) []byte {
		cmd := exec.Command(terraformPath(), args...)
		cmd.Dir, cmd.Env = work, env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("terraform %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return out
	}
	run("init", "-no-color")
	run("apply", "-auto-approve", "-no-color")
	var parsed map[string]struct {
		Value any `json:"value"`
	}
	if err := json.Unmarshal(run("output", "-json"), &parsed); err != nil {
		t.Fatal(err)
	}
	out := make(map[string]string, len(parsed))
	for k, v := range parsed {
		out[k] = fmt.Sprint(v.Value)
	}
	return out
}

func expectOutputs(t *testing.T, got, want map[string]string) {
	t.Helper()
	for k, w := range want {
		if g, ok := got[k]; !ok || g != w {
			t.Errorf("output %s = %q, want %q", k, g, w)
		}
	}
}

// consumerSource is the offline context-consumer fixture (an absolute path: tests run in a temp dir).
func consumerSource(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("..", "..", "testdata", "consumer"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// requireRegistryModule skips tests that download raringgroup/context/null from the public registry
// (a git clone from GitHub) when it cannot be reached.
func requireRegistryModule(t *testing.T) {
	t.Helper()
	requireTerraform(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, "git", "ls-remote", "--exit-code", "https://github.com/raringgroup/terraform-null-context", "HEAD").Run(); err != nil {
		t.Skipf("raringgroup/terraform-null-context is not reachable: %v", err)
	}
}

// The reported bug: a null id_length_limit in `self` was typed as a null string, so the consumer's
// `var.id_length_limit == null ? var.context.id_length_limit : ...` produced the string "0".
func TestDataSource_SelfIsTypedForConsumers(t *testing.T) {
	requireTerraform(t)
	cfg := fmt.Sprintf(`
provider "null-context" {
  namespace   = "acme"
  project     = "platform"
  environment = "dev"
  stage       = "rcon"
}
data "null-context" "child" { name = "data" }
data "null-context" "limited" {
  name            = "data"
  id_length_limit = 54
}
module "unset" {
  source  = %[1]q
  context = data.null-context.child.self
}
module "normalized" {
  source  = %[1]q
  context = data.null-context.child.normalized_context
}
module "limited" {
  source  = %[1]q
  context = data.null-context.limited.self
}
output "unset_limit"      { value = module.unset.id_length_limit_json }
output "unset_enabled"    { value = module.unset.enabled_json }
output "unset_order"      { value = module.unset.label_order_json }
output "unset_tags"       { value = module.unset.labels_as_tags_json }
output "normalized_limit" { value = module.normalized.id_length_limit_json }
output "limited_limit"    { value = module.limited.id_length_limit_json }
`, consumerSource(t))
	expectOutputs(t, applyConfig(t, cfg), map[string]string{
		"unset_limit":      "0", // the number 0; with a null string in `self` the consumer got the string "0"
		"unset_enabled":    "true",
		"unset_order":      `["namespace","name"]`, // [] in self falls through coalescelist to the consumer default
		"unset_tags":       `["default"]`,          // the module's own value in `self` for an unset labels_as_tags
		"normalized_limit": "0",                    // the number 0 (jsonencode would print "0" in quotes for a string)
		"limited_limit":    "54",
	})
}

// Same typing through the function entry point (Terraform >= 1.8).
func TestFunction_SelfIsTypedForConsumers(t *testing.T) {
	requireTerraform(t)
	if !terraformAtLeast(t, 1, 8) {
		t.Skip("provider-defined functions need Terraform >= 1.8")
	}
	cfg := fmt.Sprintf(`
locals { root = provider::null-context::label(null, { namespace = "acme", name = "data" }) }
module "m" {
  source  = %q
  context = local.root.self
}
output "limit" { value = module.m.id_length_limit_json }
`, consumerSource(t))
	expectOutputs(t, applyConfig(t, cfg), map[string]string{"limit": "0"})
}

const moduleChainConfig = `
provider "null-context" {
  namespace   = "acme"
  project     = "platform"
  environment = "dev"
  stage       = "rcon"
}

# Provider chain: data source -> data source -> the real module.
data "null-context" "child" { name = "data" }
module "cross" {
  source  = "raringgroup/context/null"
  version = "1.0.0"
  context = data.null-context.child.self
  name    = "cross"
}

# A limited context (id_length_limit = 54) must give the module's truncated id and hash.
data "null-context" "limited" {
  name            = "data"
  id_length_limit = 54
}
module "cross_limited" {
  source     = "raringgroup/context/null"
  version    = "1.0.0"
  context    = data.null-context.limited.self
  name       = "cross"
  attributes = ["a-deliberately-long-attribute-chain", "that-exceeds-the-configured-limit"]
}

# project is in the id only when label_order says so (the module default leaves it out).
data "null-context" "with_project" {
  label_order = ["namespace", "project", "environment", "stage", "name", "attributes"]
}
module "cross_project" {
  source  = "raringgroup/context/null"
  version = "1.0.0"
  context = data.null-context.with_project.self
  name    = "cross"
}

# The module-only chain, as the control.
module "m_root" {
  source      = "raringgroup/context/null"
  version     = "1.0.0"
  namespace   = "acme"
  project     = "platform"
  environment = "dev"
  stage       = "rcon"
}
module "m_child" {
  source          = "raringgroup/context/null"
  version         = "1.0.0"
  context         = module.m_root.self
  name            = "data"
  id_length_limit = 54
}
module "m_cross_limited" {
  source     = "raringgroup/context/null"
  version    = "1.0.0"
  context    = module.m_child.self
  name       = "cross"
  attributes = ["a-deliberately-long-attribute-chain", "that-exceeds-the-configured-limit"]
}

output "id"                  { value = module.cross.id }
output "id_length_limit"     { value = jsonencode(module.cross.id_length_limit) }
output "tag_name"            { value = module.cross.tags["Name"] }
output "limited_id"          { value = module.cross_limited.id }
output "limited_id_full"     { value = module.cross_limited.id_full }
output "limited_limit"       { value = jsonencode(module.cross_limited.id_length_limit) }
output "limited_equals_ctrl" { value = module.cross_limited.id == module.m_cross_limited.id && module.cross_limited.id_full == module.m_cross_limited.id_full }
output "project_id"          { value = module.cross_project.id }
`

// The reported repro, against the real module raringgroup/context/null 1.0.0.
func TestDataSource_SelfAsContextOfRegistryModule(t *testing.T) {
	requireRegistryModule(t)
	expectOutputs(t, applyConfig(t, moduleChainConfig), map[string]string{
		"id":                  "acme-dev-rcon-cross",
		"id_length_limit":     "0", // the number 0; the bug returned the string "0" and id ""
		"tag_name":            "acme-dev-rcon-cross",
		"limited_id":          "acme-dev-rcon-cross-a-deliberately-long-attribut-48fc0",
		"limited_id_full":     "acme-dev-rcon-cross-a-deliberately-long-attribute-chain-that-exceeds-the-configured-limit",
		"limited_limit":       "54",
		"limited_equals_ctrl": "true",
		"project_id":          "acme-platform-dev-rcon-cross",
	})
}
