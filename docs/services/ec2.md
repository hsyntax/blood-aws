[All services](../../README.md#services) · [Installation](../installation.md)

# EC2

Provide `ec2.Live()` over `aws.Transport`. The layer encodes the EC2 Query API
and decodes XML into typed instances and service errors.

```blood
priv fn instances() -> ec2.DescribeInstancesOutput needs { ec2.Client } fails { aws.Error } {
    ec2.Client.describe_instances(ec2.DescribeInstancesInput { max_results: .Some(5) })?
}
```

| Method | Inputs | Retry behavior |
| --- | --- | --- |
| `describe_instances` | Instance IDs, filters or a page token | Eligible |
| `run_instances` | Launch template ID, optional version, count, client token and network overrides | Only with a nonempty client token |
| `terminate_instances` | A nonempty vector of instance IDs | Eligible |

## Pagination

Set `max_results` between 5 and 1,000 when listing without explicit instance
IDs. Call `input.next_page(page)?` to forward `next_token` and keep filters
unchanged. The client rejects an immediately repeated token. Each result
has an `instance_id`. Fields such as `state` and `subnet_id` may be absent.
An element that EC2 sends empty decodes to `.Some("")`.

A response can hold up to 8 MiB and 524,288 XML elements. Lower
`max_results` if a page of heavily tagged instances exceeds the byte limit.

## Launches

Use one stable client token for retries of the same launch with the same
parameters. If a response is lost, reconcile the launch before issuing
another one. The consuming application owns resource lifecycle and cleanup.

Set `RunInstancesInput.delete_on_termination` to `.Some(true)` to delete
the primary network interface when the instance terminates, or `.Some(false)`
to keep it. Either value selects device index 0 even without other network
overrides. The default `.None` omits `NetworkInterface.1.DeleteOnTermination`.

[Inputs, outputs and service](../../aws/ec2/generated) ·
[Retry policy](../configuration.md#timeouts-and-retries)
