# Changelog

## 0.1.2

Bug fix: `self`, `normalized_context` and `legacy` returned every unset field as a null **string**, whatever the field's real type.

- **Symptom:** passing `data.null-context.X.self` as `context` to a module such as `raringgroup/context/null` 1.0.0 produced `id = ""` and `id_length_limit = "0"` (a string), because the module's `x == null ? 0 : x` pattern unified the number `0` with the null string. `id_full` was still correct.
- **Fix:** the three objects are built field by field with the module's types and typed nulls (`id_length_limit` number, `enabled` bool, `attributes`/`label_order` list, `labels_as_tags` set, `tags`/`additional_tag_map` map, `descriptor_formats` map of objects, the rest string; `legacy.label_order` is a set like the module). Both the data source and `provider::null-context::label()` are fixed.
- **Default:** an unset `id_length_limit` stays a **null number** in `self` and `legacy` (the module's behaviour); `normalized_context` carries the applied default `0`.
- **No ID or tag changes:** all 361 golden vectors still match the module (0 mismatches) through the data source and the function.
- **Tests:** unit test of the types against the module's, consumer tests (offline fixture and the real registry module, including a limit of 54 and its hash), `make provider-roundtrip` (v0.1.1: 756 mismatches, v0.1.2: 0) and 6 new mutations.

## 0.1.1

Release pipeline: non-interactive GPG signing of the checksums file.

## 0.1.0

First release: `data "null-context"` and `provider::null-context::label()`, exact parity with the `null-context` module.
