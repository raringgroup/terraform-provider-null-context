## ----------------------------------------------------------------------------
##  Copyright 2026 Raring Group LLC
##
##  Licensed under the Apache License, Version 2.0 (the "License");
##  you may not use this file except in compliance with the License.
##  You may obtain a copy of the License at
##
##     http://www.apache.org/licenses/LICENSE-2.0
##
##  Unless required by applicable law or agreed to in writing, software
##  distributed under the License is distributed on an "AS IS" BASIS,
##  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
##  See the License for the specific language governing permissions and
##  limitations under the License.
## ----------------------------------------------------------------------------

# Test fixture: a minimal context consumer that uses the same expressions as the null-context module,
# so the provider's typed `self` is checked offline. See internal/provider/provider_test.go.

variable "context" {
  type    = any
  default = {}
}

variable "enabled" {
  type    = bool
  default = null
}

variable "id_length_limit" {
  type    = number
  default = null
}

variable "label_order" {
  type    = list(string)
  default = null
}

variable "labels_as_tags" {
  type    = set(string)
  default = null
}

locals {
  # Step 1 is the module's exact pattern; step 2 applies a default like the module's `local.defaults`.
  # Terraform unifies the types of BOTH branches of a conditional, even the one not selected: when the
  # context has a null *string* here, the default number 0 becomes the string "0".
  input_limit     = var.id_length_limit == null ? var.context.id_length_limit : var.id_length_limit
  id_length_limit = local.input_limit == null ? 0 : local.input_limit

  input_enabled = var.enabled == null ? var.context.enabled : var.enabled
  enabled       = local.input_enabled == null ? true : local.input_enabled

  input_order = var.label_order == null ? var.context.label_order : var.label_order
  label_order = local.input_order == null ? ["namespace", "name"] : coalescelist(local.input_order, ["namespace", "name"])

  input_tags     = var.labels_as_tags == null ? var.context.labels_as_tags : var.labels_as_tags
  labels_as_tags = local.input_tags == null ? ["default"] : local.input_tags
}

# jsonencode shows the real type: 0 for a number, "0" for a string.
output "id_length_limit_json" { value = jsonencode(local.id_length_limit) }
output "enabled_json" { value = jsonencode(local.enabled) }
output "label_order_json" { value = jsonencode(local.label_order) }
output "labels_as_tags_json" { value = jsonencode(local.labels_as_tags) }
