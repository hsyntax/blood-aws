# Generator planning audit

## Protocol identity

The upstream reader extracted everything after `protocols#` in a service
trait. A [Smithy shape ID](https://smithy.io/2.0/spec/model.html#shape-id)
includes the namespace. On the unmodified snapshot a service declaring
`aws.protocols#restJson1` and `demo.protocols#awsJson1_0` selected AWS JSON
1.0. The foreign trait alone could also select a backend.

[The service trait reader](../../sdk/codegen/model.blood) checks the full trait ID before a supported
name can participate in selection or require HTTP/2 for event streams.
For a foreign lookalike the diagnostic keeps the complete ID. The model
checks seven protocols in four namespaces under two event transport
settings. Each of the 42 foreign cases also runs alongside a genuine REST
JSON declaration in both orders.

## Coverage and limits

- The REST input model checks 90 combinations across JSON and XML, five
  binding locations, three targets and three operation configurations.
  Fourteen render a method and typed field with the expected HTTP metadata,
  66 produce explicit skip reasons and ten refuse an unresolved reference.
  A successful generator exit alone cannot establish operation coverage.
- Two seeded properties exercise collisions among field names and operation
  names, including raw keywords and numbered suffixes. They check unique
  identifiers, wire names, repeatable files and stable client declarations
  when the service lists operations in a different order. Both derived and
  explicitly emitted service declarations are compared.
- The tests exercise generated source and plans. They do not establish
  runtime serialization or validate arbitrary Smithy documents. For example,
  the reader accepted an invalid member with both `httpHeader` and
  `httpQuery`, choosing the query binding. Validate models against the
  [Smithy HTTP binding rules](https://smithy.io/2.0/spec/http-bindings.html)
  before treating them as trusted inputs.

Run the models and properties from the repository root. The second command
replays 100 cases for each seeded property.

```sh
audit/guizmaii/run.sh sdk/codegen/planner_tests.blood
audit/guizmaii/run.sh sdk/codegen/planner_tests.blood --seeds 73603:100
```
