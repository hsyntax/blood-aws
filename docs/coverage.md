[blood-aws](../README.md) · [Smithy code generation](codegen.md)

# Inspect generator coverage

Run from the repository root. The first command builds the generator. The
report reads only the lockfile and the requested pinned models. It writes
deterministic JSON to stdout and works with the entire SDK tree absent.

```sh
BLOOD_REMOTE=always make generator
./target/codegen --coverage > target/coverage.json
jq '.summary' target/coverage.json
./target/codegen --coverage lambda | jq '
  .services[].operations[] | select(.status == "candidate") | {id, replay}'
```

To find all operations affected by a specific limitation, filter on
`blockers[].code`. Each detail identifies the rejected trait, shape or
generator check.

```sh
jq -r '.services[].operations[] | .id as $id | .blockers[]
  | select(.code == "public_types") | [$id, .detail] | @tsv' target/coverage.json
```

## Interpret an operation

Each row identifies the operation by its full Smithy ID. `selected` reflects
membership in the lockfile. `replay` is the explicit policy for that ID or
`Unreviewed`. Being a GET or carrying a read-only trait grants no permission
to retry. The generator still requires a reviewed policy for every operation
it emits.

| Status | Meaning |
| --- | --- |
| `selected` | The operation is selected and passed its individual technical checks. |
| `candidate` | The operation passed those checks and is outside the selection. |
| `blocked` | At least one technical check failed. A selected operation can also be blocked after a model change. |

For Lambda reads the probe runs the actual trait, request, public type,
modeled error and pagination emitters, discarding their output. Other
operations use the applicable reviewed projection when one exists. A missing
projection can also list model features that need review, such as checksums,
endpoint discovery, waiters and pagination. Binding failures, including event
streams, prevent further lowering for the affected operation.

A candidate still needs API and replay review, selection, generation and
tests. Probes examine one operation at a time. They do not compile the
generated code, check all shared type conflicts, verify wire interoperability
or detect stale SDK files. Use `make check-generated` and the
[verification suite](verification.md) after expanding the selection.

## Read the totals

The root contains the pinned `revision`, a `summary` and `services` in lockfile
order. Each service has its own summary and operations sorted by Smithy ID.
The optional service argument limits both the rows and the root totals.
A summary counts `total`, `selected`, `unreviewed`, `candidates` and `blocked`.
Selection and replay are independent of technical status, so counts can
overlap. Each entry in `summary.blockers` counts affected operations once
per code, even if several traits share a code.

An invalid pin, broken model graph or unknown service filter fails the
command. A valid model with unsupported operations produces a report, even
for a service without a registered generator.
