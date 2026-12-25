[All services](../../README.md#services) · [Installation](../installation.md)

# Amazon Simple Email Service (SES v1)

Provide `ses.Live()` over `aws.Transport`. The generated
[SendEmail](../../aws/ses/generated/send_email.blood) client supports plain
text messages addressed to 1–50 recipients. It uses AWS Query, the regional
`email` endpoint and the `ses` signing scope.

```blood
priv fn send_code(recipient: str, code: str) -> str needs { ses.Client } fails { aws.Error } {
    let result = ses.Client.send_email(ses.SendEmailInput {
        source: "verify@example.com",
        destination: ses.Destination { to_addresses: [recipient.clone()] },
        message: ses.Message {
            subject: ses.Content { data: "Verify your email" },
            body: ses.Body {
                text: ses.Content { data: "Your code is $code.\n", charset: .Some("UTF-8") },
            },
        },
    })?
    result.message_id
}
```

Use a verified sender identity. The subject and body can each specify a
charset. The client rejects control characters in header values and allows
line breaks in the text body. SES checks full mailbox syntax and the final
message size.

A successful response identifies the queued message. Delivery may still
fail. The request has replay policy `.Never`. A timeout or dropped response
can occur after the service accepts the message, so retrying may send a
duplicate.

Use `ses.SendEmailError.classify(err)` to distinguish known errors such as
`.MessageRejected` from `.Other(code)`. The client retains the HTTP status
and suppresses the service's message text, which may include private data.
An unrecognized error code that appears anywhere in the submitted form,
including inside a verification email, becomes `.Other("Unknown")`.
The mock recorder retains the request body. Use synthetic recipients and
codes in fixtures.
