[All services](../../README.md#services) · [Installation](../installation.md)

# EC2

Provide `ec2.Live()` over `aws.Transport`. The layer encodes the EC2 Query API
and decodes XML into typed instances, security groups and service errors.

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
| `describe_security_groups` | A nonempty vector of group IDs and an optional page token | Eligible |
| `authorize_security_group_ingress` | Group ID and a nonempty vector of permissions | Never |
| `update_security_group_rule_descriptions_ingress` | Group ID and permissions with updated source descriptions | Never |
| `revoke_security_group_ingress` | Group ID, protocol, port range and IPv4 CIDR | Never |

## Pagination

Set `max_results` between 5 and 1,000 when listing without explicit instance
IDs. Call `input.next_page(page)?` to forward `next_token` and keep filters
unchanged. The client rejects an immediately repeated token. Each result
has an `instance_id`. Fields such as `state` and `subnet_id` may be absent.
An element that EC2 sends empty decodes to `.Some("")`.

A response can hold up to 8 MiB and 524,288 XML elements. Lower
`max_results` if a page of heavily tagged instances exceeds the byte limit.

## Verify a worker and inspect ingress

`describe_instances` returns the instance's optional `public_ip_address`,
`tags` (key and value) and `security_groups` (group ID). Tags preserve
empty values. Duplicate tag keys fail decoding. Before issuing credentials,
check that the returned ID, state, ownership tags, attached groups and
address match the expected worker.

```blood
priv fn groups(id: str) -> ec2.DescribeSecurityGroupsOutput
    needs { ec2.Client } fails { aws.Error } {
    ec2.Client.describe_security_groups(ec2.DescribeSecurityGroupsInput {
        group_ids: [id.clone()],
    })?
}
```

Follow `input.next_page(page)?` and check that each requested group was
returned. Each `group.ip_permissions` entry exposes `ip_protocol`,
optional signed `from_port` and `to_port`, and four source lists.
Inspect `ip_ranges`, `ipv6_ranges`, `user_id_group_pairs` and
`prefix_list_ids` even when a rule also contains a recognized IPv4 range.
Unknown permission fields, missing permission lists and malformed source
rows fail decoding. An empty `ipPermissions` element means no ingress.

TCP and UDP rules, including protocol numbers 6 and 17, require both ports
in ascending order or equal, within 0–65535. For ICMP and ICMPv6, the
fields are a type and a code. Each must be `-1` or within 0–255, and
a type of `-1` requires a code of `-1`. ICMP requires both fields.
All-protocol and ICMPv6 rules can omit both fields.

## Change ingress

Use a single-address CIDR and an explicit description for a worker SSH
grant. The application owns expiry and cleanup.

```blood
priv fn grant(id: str, cidr: str, expiry: u64) needs { ec2.Client } fails { aws.Error } {
    let rule = ec2.IpPermission {
        ip_protocol: "tcp", from_port: 22, to_port: 22,
        ip_ranges: [ec2.IpRange { cidr_ip: cidr.clone(), description: .Some("boiler-$expiry") }],
    }
    let _ = ec2.Client.authorize_security_group_ingress(ec2.AuthorizeSecurityGroupIngressInput {
        group_id: id.clone(), ip_permissions: [rule],
    })?
}
```

This write projection supports TCP and UDP port ranges. Use the same
`IpPermission` type to update descriptions. Revoke a single IPv4 range
using the top-level `cidr_ip`, `ip_protocol`, `from_port` and `to_port`
fields. The client requires a positive acknowledgement and rejects
unmatched revoke permissions. Re-read the group after an ambiguous failure.
Use `ec2.AuthorizeSecurityGroupIngressError.classify(err)` to distinguish
`.Some(.InvalidPermissionDuplicate)` from other failures.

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
