#!/usr/bin/env python3
# ----------------------------------------------------------------------------
#  Copyright 2026 Raring Group LLC
#
#  Licensed under the Apache License, Version 2.0 (the "License");
#  you may not use this file except in compliance with the License.
#  You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
#  Unless required by applicable law or agreed to in writing, software
#  distributed under the License is distributed on an "AS IS" BASIS,
#  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
#  See the License for the specific language governing permissions and
#  limitations under the License.
# ----------------------------------------------------------------------------

"""Round trip: feed the provider's `self` to the real module as `context`, for every golden vector.

check_provider.py proves the provider's *values* equal the module's. This proves its *types* are
accepted by the module: a data source `self` used as `var.context` must make the module recompute the
same outputs as the vector expects. A null field typed as a null string instead of its real type
(for example `id_length_limit` as a null string) turns the number 0 into the string "0" inside the
module and blanks `id`; this check fails on that.

Usage: python3 tools/vectors/check_roundtrip.py --vectors testdata/vectors.json \\
          --provider-dir ./bin --module ../null-context [--terraform terraform]
"""
import argparse, json, os, shutil, subprocess, sys, tempfile

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from check_provider import ADDR, SCALARS, nfc  # noqa: E402

# Module outputs that must be reproduced when the module is driven only by `context = <provider self>`.
CHECKED = ["id", "id_full", "dns_name", "enabled", "namespace", "tenant", "environment", "name", "stage", "delimiter",
           "attributes", "tags", "additional_tag_map", "label_order", "regex_replace_chars", "id_length_limit",
           "tags_as_list_of_maps", "descriptors", "dns_name_format", "domain_name"]


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--vectors", required=True)
    ap.add_argument("--provider-dir", required=True)
    ap.add_argument("--module", required=True, help="path to the reference null-context module")
    ap.add_argument("--terraform", default="terraform")
    a = ap.parse_args()
    vf = json.load(open(a.vectors))
    work = tempfile.mkdtemp(prefix="ctxround-")
    os.makedirs(os.path.join(work, "j"))
    rc = os.path.join(work, "tfrc")
    open(rc, "w").write('provider_installation {\n  dev_overrides { "%s" = "%s" }\n  direct {}\n}\n' % (ADDR, os.path.abspath(a.provider_dir)))
    env = dict(os.environ, TF_CLI_CONFIG_FILE=rc, TF_IN_AUTOMATION="1")
    mod = os.path.abspath(a.module)

    hcl = ['terraform {\n  required_providers { null-context = { source = "raringgroup/null-context" } }\n}\n', 'provider "null-context" {}\n']
    outs = []
    for v in vf["vectors"]:
        n = v["name"]
        json.dump(nfc(v["inputs"]), open(os.path.join(work, "j", n + ".vars.json"), "w"))
        has_ctx = "context" in v
        if has_ctx:
            json.dump(nfc(v["context"]), open(os.path.join(work, "j", n + ".ctx.json"), "w"))
        if v["kind"] == "base":
            ds_ctx = f'  context = jsondecode(file("j/{n}.ctx.json"))\n' if has_ctx else ""
        else:
            ds_ctx = f'  context = data.null-context.{v["from"]}.{v["via"]}\n'
        hcl.append(f'locals {{\n  v_{n} = jsondecode(file("j/{n}.vars.json"))\n}}\n')
        body = ds_ctx
        for k in SCALARS:
            if v["inputs"].get(k) is not None:
                body += f"  {k} = local.v_{n}.{k}\n"
        hcl.append(f'data "null-context" "{n}" {{\n{body}}}\n')
        # The module is driven ONLY by the provider's self.
        hcl.append(f'module "m_{n}" {{\n  source  = "{mod}"\n  context = data.null-context.{n}.self\n}}\n')
        outs.append(f'    {n} = jsonencode({{ ' + ", ".join(f"{o} = module.m_{n}.{o}" for o in CHECKED) + ' })')
    hcl.append('output "rt" {\n  value = {\n' + "\n".join(outs) + '\n  }\n}\n')
    open(os.path.join(work, "main.tf"), "w").write("\n".join(hcl))

    for cmd in (["init", "-no-color", "-input=false"], ["apply", "-auto-approve", "-no-color", "-input=false"]):
        r = subprocess.run([a.terraform] + cmd, cwd=work, env=env, capture_output=True, text=True)
        if r.returncode != 0:
            sys.stderr.write((r.stdout + r.stderr)[-6000:])
            raise SystemExit(f"terraform {cmd[0]} failed")
    res = json.loads(subprocess.run([a.terraform, "output", "-json", "rt"], cwd=work, env=env, capture_output=True, text=True).stdout)
    bad = 0
    for v in vf["vectors"]:
        got = json.loads(res[v["name"]])
        for k in CHECKED:
            if got.get(k) != v["expect"][k]:
                bad += 1
                print(f"MISMATCH [roundtrip] {v['name']} .{k}\n   got : {json.dumps(got.get(k), sort_keys=True)[:300]}\n   want: {json.dumps(v['expect'][k], sort_keys=True)[:300]}")
    shutil.rmtree(work, ignore_errors=True)
    print(f"roundtrip: {len(vf['vectors'])} vectors x {len(CHECKED)} outputs, {bad} mismatches")
    sys.exit(1 if bad else 0)


if __name__ == "__main__":
    main()
