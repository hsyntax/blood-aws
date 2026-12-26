# Source acknowledgements

The libcurl bridge and EC2 Query parser adapt the Blood Boiler controller
working tree. The following notice applies to the Blood Boiler portions.

MIT License

Copyright (c) 2026 Harish Subramanium

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.

## AWS API models

The [Smithy JSON models](models/) come from
[aws/api-models-aws](https://github.com/aws/api-models-aws/tree/2db75858fb106a3570a7f936172e785c7b2f12c1).
The SSO OIDC model omits the upstream `smithy.api#examples` traits, which
contain credential examples. The other models are unmodified.
The Blood sources under each service's `generated/` directory adapt selected
operations from these models. See the [Apache 2.0 license](models/LICENSE)
and [upstream notice](models/NOTICE).

Copyright Amazon.com, Inc. or its affiliates. All Rights Reserved.

## AWS endpoint partitions

The [generator's partition DNS suffixes](codegen/endpoint_rules.blood) are
adapted from [AWS SDK for Go v2 v1.49.1](https://github.com/aws/aws-sdk-go-v2/blob/v1.49.1/internal/endpoints/awsrulesfn/partitions.json)
under the [Apache 2.0 license](models/LICENSE).

## Generator evaluation

[The isolated snapshot](vendor/guizmaii/) comes from
[guizmaii-opensource/blood-aws](https://github.com/guizmaii-opensource/blood-aws/tree/0dba515f041e0038d2b4e97ae1ecf1697a3bf86b).
Copyright 2026 The blood-aws authors. Distributed under the
[Apache 2.0 license](vendor/guizmaii/LICENSE) with the original
[notices for models, protocol cases and test vectors](vendor/guizmaii/NOTICE).

The [REST audit cases](audit/guizmaii/rest.md) adapt tests from
[Smithy](https://github.com/smithy-lang/smithy/tree/3109c8e7815d26375dc8f123afc6edff31f8defc/smithy-aws-protocol-tests/model).
Copyright 2019 Amazon.com, Inc. or its affiliates. All Rights Reserved.
The EC2 fixture patch adapts the AWS API models above. The
[Apache 2.0 license](vendor/guizmaii/LICENSE) applies to these adaptations.
