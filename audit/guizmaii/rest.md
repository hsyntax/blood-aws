# REST protocol audit

Run the focused checks from the repository root.

```sh
audit/guizmaii/run.sh aws/rest_audit_tests.blood codegen/rest_audit_tests.blood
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

## Two confirmed generation gaps

The [generator tests](codegen/rest_audit_tests.blood) use reduced Smithy JSON
models. Each test passes when it reproduces an upstream limitation.
Neither contributes to the 29 cases above. Replace each diagnostic with a
positive generation and wire test when support lands.

* [XmlAttributes](https://github.com/smithy-lang/smithy/blob/3109c8e7815d26375dc8f123afc6edff31f8defc/smithy-aws-protocol-tests/model/restXml/document-xml-attributes.smithy)
  places an XML attribute on a synthesized request root. The generator
  succeeds but emits a skip comment in place of the operation. Check the
  operation set even after a successful generator exit. Explicit payload
  attributes work in the related runtime case above.
* [XmlLists](https://github.com/smithy-lang/smithy/blob/3109c8e7815d26375dc8f123afc6edff31f8defc/smithy-aws-protocol-tests/model/restXml/document-lists.smithy)
  contains `nestedStringList`, a list of lists of strings. The planner
  refuses the whole service, including an unrelated operation.

## Attribution

Smithy
Copyright 2019 Amazon.com, Inc. or its affiliates. All Rights Reserved.

The test cases and reduced models are adapted to Blood and Smithy JSON from
the pinned Smithy sources under the [Apache License 2.0](../../vendor/guizmaii/LICENSE).
