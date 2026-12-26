# REST protocol audit

Run the focused checks from the repository root.

```sh
audit/guizmaii/run.sh sdk/aws/rest_audit_tests.blood sdk/codegen/rest_audit_tests.blood
audit/guizmaii/run.sh sdk/codegen/inventory_tests.blood --show-output
audit/guizmaii/run.sh sdk/codegen/xml_attribute_tests.blood sdk/codegen/xml_nested_tests.blood
audit/guizmaii/run.sh sdk/aws/xml_attribute_tests.blood sdk/aws/xml_nested_tests.blood --seeds 73603:100
```

## Runtime coverage

The [runtime tests](aws/rest_audit_tests.blood) adapt 29 client cases from
[Smithy's AWS protocol tests at 3109c8e](https://github.com/smithy-lang/smithy/tree/3109c8e7815d26375dc8f123afc6edff31f8defc/smithy-aws-protocol-tests/model).
Each direction counts separately. Nine Blood tests group related cases.
Handwritten service declarations exercise `@derive(aws.Client)`. The tests
inspect requests at `aws.Call` before transport and feed the published
response values into the decoder independently. Expected documents use
compact formatting. Exact request body checks also guard the current
writer's formatting, which is stricter than semantic document equality.

| Smithy model file | Cases | Requests | Responses |
| --- | --- | ---: | ---: |
| Both protocols, `http-labels.smithy` | All label types, escaping, greedy labels | 6 | 0 |
| Both protocols, `datetime-offsets.smithy` | Positive and negative offsets | 0 | 4 |
| Both protocols, `fractional-seconds.smithy` | Millisecond precision | 0 | 2 |
| `restJson1/json-structs.smithy` | Blob, default timestamp and three member formats | 5 | 5 |
| `restXml/document-xml-attributes.smithy` | XmlAttributesInMiddle on an explicit payload | 1 | 1 |
| `restXml/http-prefix-headers.smithy` | Present, absent and empty prefix header values | 3 | 2 |

These cases do not cover the full Smithy suite, the Smithy IDL compiler,
endpoint selection, signing, transport or live AWS behavior.

## Generated REST XML clients

The [generator tests](codegen/rest_audit_tests.blood) use a reduced Smithy JSON
model with two operations that upstream skipped or refused. The inventory
test generates the client into a separate workspace, compiles it and runs
the wire tests below. They supplement the 29 cases above.

* [XmlAttributes](https://github.com/smithy-lang/smithy/blob/3109c8e7815d26375dc8f123afc6edff31f8defc/smithy-aws-protocol-tests/model/restXml/document-xml-attributes.smithy)
  places an attribute on a synthesized root. The [wire test](conformance/attribute_tests.blood)
  checks both published requests and the published response, plus missing,
  empty and escaped response attributes. A 48-case Blood model varies the
  binding direction, wire name, required status and target type.
* [XmlLists](https://github.com/smithy-lang/smithy/blob/3109c8e7815d26375dc8f123afc6edff31f8defc/smithy-aws-protocol-tests/model/restXml/document-lists.smithy)
  contains `nestedStringList`, a list of lists of strings. The
  [wire test](conformance/list_tests.blood) isolates that member in a
  request and a response. A 36-case model checks nested collection
  handling. The planner still refuses sparse inner collections, maps
  inside lists and custom inner item names.

## Attribution

Smithy
Copyright 2019 Amazon.com, Inc. or its affiliates. All Rights Reserved.

The test cases and reduced models are adapted to Blood and Smithy JSON from
the pinned Smithy sources under the [Apache License 2.0](../../sdk/LICENSE).
