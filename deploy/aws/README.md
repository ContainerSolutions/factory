# AWS kit

How to run our dispatcher at `https://factory.ccf.container-solutions.com` on AWS, in eu-west-2
([P4](../../design/proposals/P4-dispatcher-on-aws.md)). The kit is plain OpenTofu resources in
this directory. One `tofu apply` creates a VPC with one public subnet, an EC2 t4g.micro with an
Elastic IP, the old state bucket (`factory-state-<account>`), the instance's role and a read-only
role for that bucket, a CloudWatch log group, the factory's records in the existing
`ccf.container-solutions.com` Route 53 zone, and a status-check alarm. The instance runs
`factory serve` and Caddy as two containers; Caddy gets the certificate from Let's Encrypt. The
dispatcher keeps its state on the instance's own disk, in `/var/lib/factory/state` (a `file://`
bucket); the S3 bucket held it before, and stays as the copy source for the switch (§9). The
secrets are SSM parameters you put by hand (§5): OpenTofu never sees them. It costs about
**$12 a month** at list price (P4 §What it costs, without the bucket's requests).

The kit deploys our instance, so its values are written in: the domain, the region, the instance
type, the image digests and `serve`'s flags. The one variable is `aws_account_id`. Another
deployment copies the directory and edits the values.

| File | What it is |
|---|---|
| `versions.tf`, `providers.tf`, `variables.tf` | OpenTofu and the AWS provider, pinned to the one account. |
| `network.tf` | the VPC, its public subnet, internet gateway and route table. |
| `state.tf` | the state URL the instance runs on, and the old state bucket and its settings (§10). |
| `iam.tf` | the instance role and the read-only role. |
| `instance.tf` | the instance, its security group, Elastic IP, log group and the non-secret parameters (the image digests and `serve`'s flags). |
| `user_data.sh.tftpl` | the boot script: swap, Docker, `factory-run`, `caddy-run`, the Caddyfile and the two systemd units. |
| `dns.tf`, `monitoring.tf`, `outputs.tf` | the A and CAA records in the existing zone, the alarm and its SNS topic, the outputs. |
| `backend.hcl.example` | the backend settings for OpenTofu's own state (§3). |
| `tests/` | `tofu test` with a mocked provider (§11). |

Commands run from `deploy/aws` unless a step says otherwise.

## 1. What you need

- **OpenTofu 1.10 or later** (CI uses 1.13). Terraform 1.10 or later works too, but the committed
  lock file is OpenTofu's: `terraform init` adds its own entries.
- **The AWS CLI v2**, with the Session Manager plugin for §9's shell.
- **The public hosted zone `ccf.container-solutions.com`** in the account, made by hand and
  delegated from `container-solutions.com` by its owners, before you apply:
  `dig +short NS ccf.container-solutions.com` answers its four name servers. The kit looks the
  zone up and adds its records; it never creates it. Caddy can't get a certificate until the zone
  is delegated.
- **An admin session on the account**, in eu-west-2:

```bash
export AWS_REGION=eu-west-2
ACCOUNT=<12-digit account ID>
```

## 2. Once: OpenTofu's state bucket

OpenTofu keeps its own state in a separate bucket, made once by hand, so the repo names no bucket.
It holds no secret. Locking uses S3's lock file (`use_lockfile`), so there is no DynamoDB table.

```bash
TFSTATE=factory-tofu-state-$ACCOUNT
aws s3api create-bucket --bucket "$TFSTATE" \
  --create-bucket-configuration LocationConstraint=eu-west-2
aws s3api put-public-access-block --bucket "$TFSTATE" --public-access-block-configuration \
  BlockPublicAcls=true,IgnorePublicAcls=true,BlockPublicPolicy=true,RestrictPublicBuckets=true
aws s3api put-bucket-versioning --bucket "$TFSTATE" --versioning-configuration Status=Enabled
aws s3api put-bucket-encryption --bucket "$TFSTATE" --server-side-encryption-configuration \
  '{"Rules":[{"ApplyServerSideEncryptionByDefault":{"SSEAlgorithm":"AES256"}}]}'
```

## 3. Init

```bash
cp backend.hcl.example backend.hcl    # git-ignored; set bucket to "factory-tofu-state-<account>"
tofu init -backend-config=backend.hcl
```

## 4. Apply

```bash
tofu apply -var aws_account_id=$ACCOUNT
```

The A record for `factory.ccf.container-solutions.com` points at the Elastic IP
(`dig +short factory.ccf.container-solutions.com` shows it). Until it resolves, Caddy retries its
certificate and the dispatcher is reachable only from the box.

The `factory` unit restarts every 5 seconds until the secrets exist (§5). That is expected.

## 5. The secrets

Each secret is a SecureString parameter under `/factory/prod/env/`, named after its environment
variable. `factory-run` reads them all when the unit starts and passes each to the container by
name. Never put a secret in `instance.tf`: its parameters are plain strings, and OpenTofu's state
would hold the value.

| Parameter (`/factory/prod/env/…`) | Value |
|---|---|
| `FACTORY_OAUTH_CLIENT_ID`, `FACTORY_OAUTH_CLIENT_SECRET` | ccf-factory's client ID and client secret. |
| `FACTORY_SESSION_KEY`, `FACTORY_CLI_TOKEN` | `openssl rand -hex 32` each. Keep the CLI token: the `factory` CLI needs it. |
| `FACTORY_SECRET_GITHUB_PUBLIC_WEBHOOK_SECRET` | the secret on ccf-factory's webhook (§8). |
| `FACTORY_SECRET_CCF_FACTORY_APP_PRIVATE_KEY` | ccf-factory's private key (PEM). |
| `FACTORY_SECRET_CCF_FACTORY_REVIEWER_APP_PRIVATE_KEY` | ccf-factory-reviewer's private key (PEM). |
| `FACTORY_SECRET_LOCAL_POOL_JOIN_TOKEN` | `openssl rand -hex 32`, while the catalog's Pool names it. |

The `FACTORY_SECRET_*` names come from the secretRefs in `compliance-framework/factory-catalog`
(`FACTORY_SECRET_<NAME>_<KEY>`, as in [`deploy/poc/README.md`](../poc/README.md) §3). A new
secretRef in the catalog means a new parameter.

Never type a value on the command line. Read a PEM from its file, and a short value from the
terminal without echo:

```bash
aws ssm put-parameter --type SecureString --overwrite \
  --name /factory/prod/env/FACTORY_SECRET_CCF_FACTORY_APP_PRIVATE_KEY \
  --value file:///path/to/ccf-factory.pem

read -rs v && aws ssm put-parameter --type SecureString --overwrite \
  --name /factory/prod/env/FACTORY_OAUTH_CLIENT_SECRET --value "$v"; unset v

v="$(openssl rand -hex 32)" && aws ssm put-parameter --type SecureString --overwrite \
  --name /factory/prod/env/FACTORY_SESSION_KEY --value "$v"; unset v
```

A value you need later, such as the CLI token, reads back with
`aws ssm get-parameter --with-decryption --name /factory/prod/env/FACTORY_CLI_TOKEN --query Parameter.Value --output text`.

Then restart the dispatcher:

```bash
aws ssm send-command --instance-ids "$(tofu output -raw instance_id)" \
  --document-name AWS-RunShellScript --parameters 'commands=["systemctl restart factory"]'
```

Rotating a secret is the same: `put-parameter --overwrite`, then the restart.

## 6. Alerts

The alarm fires when the instance fails its EC2 status checks for two minutes, and notifies the
`factory-alerts` topic. Subscribe to it, then confirm the mail AWS sends:

```bash
aws sns subscribe --topic-arn "$(tofu output -raw alerts_topic_arn)" \
  --protocol email --notification-endpoint <you@container-solutions.com>
```

## 7. Check it

- `https://factory.ccf.container-solutions.com/` serves the UI once the name resolves.
- The logs are in the CloudWatch log group `/factory/prod`, one stream per container:
  `aws logs tail /factory/prod --follow --log-stream-names factory` (or `caddy`). The dispatcher's
  are JSON.

## 8. Point GitHub and the agents at it

- ccf-factory's webhook URL: `https://factory.ccf.container-solutions.com/hooks/github-public`, with
  the secret from §5.
- ccf-factory's callback URL: `https://factory.ccf.container-solutions.com/api/v1/auth/callback`.
- Agents: enroll each host against the new URL, as in [`deploy/poc/README.md`](../poc/README.md)
  §8, with `--dispatcher https://factory.ccf.container-solutions.com`, and
  `--server https://factory.ccf.container-solutions.com` on `factory agent enroll` (with the CLI
  token from §5 in `FACTORY_CLI_TOKEN`). They keep the default long poll.

## 9. Operating

**Upgrade or roll back the dispatcher.** Change the digest (and its version comment) in
`aws_ssm_parameter.image` in `instance.tf`, then apply and restart:

```bash
tofu apply -var aws_account_id=$ACCOUNT
aws ssm send-command --instance-ids "$(tofu output -raw instance_id)" \
  --document-name AWS-RunShellScript --parameters 'commands=["systemctl restart factory"]'
```

Roll back only to a release that reads the state: a state written by a newer release may not load
on an older one. Caddy's image is `aws_ssm_parameter.caddy_image`; restart `caddy` after changing
it. `serve`'s flags are `aws_ssm_parameter.args`; restart `factory`.

**Restarts drop webhooks.** On start the dispatcher recovers what GitHub sent since just before it
started, but a webhook sent while it was down fails and GitHub doesn't retry it. After an upgrade,
redeliver anything from that window from the App's delivery log (App settings → Advanced → Recent
Deliveries → Redeliver).

**Memory.** A t4g.micro has 1 GB, shared by the dispatcher, Docker, Caddy and the SSM agent.
The boot script keeps the dispatcher inside it:

- **Swap.** A 2 GB swapfile, `/swapfile` (0600, in `/etc/fstab`), on before the units start, with
  `vm.swappiness = 10` (`/etc/sysctl.d/90-factory-swap.conf`): the kernel swaps only under
  pressure, so a burst slows the box down instead of killing the dispatcher. It takes 2 GB of
  the 8 GB root volume.
- **A memory limit.** The `factory` container may use 768 MiB of RAM and as much again of swap
  (`--memory 768m --memory-swap 1536m`), and `GOMEMLIMIT=600MiB` is the Go runtime's soft limit
  inside it: the GC works harder as the heap nears it. Past the container's limit the kernel
  OOM-kills the dispatcher in its own cgroup and nothing else: the container exits, and the unit
  restarts it 5 seconds later. `--init` runs tini as PID 1, so the container ends with `serve`.
  The log shows the limit at start (`memory limit`, `source` `GOMEMLIMIT`). Without
  `GOMEMLIMIT`, `serve` sets 75% of its cgroup's limit, or of the host's memory.
- **24 hours of history.** `serve` runs with `--retention 24h`: runs (with their transcripts),
  events, effects, budget counters and finished tasks older than a day are deleted by the
  sweeper, which runs at start and then every 10 minutes (a finished task a day after it
  finished). Work items, unfinished tasks, agents and approvals are kept. `factory state` and the
  UI show only the last day's runs.
- **Event views.** Each event evaluated against a work item keeps, in its processed mark
  (`EventStatus`), the work item view the rules read, for `factory rules fixture`: at most
  64 KiB (a larger one isn't kept, and `getEventFixture` answers `409 fixture-too-large`). The
  sweeper doesn't age marks out (they keep a restart from processing an event twice), so the
  views stay until their work item is deleted.

The state holds no Event's raw webhook (only the facts rules match), and no lock: locks are
create-only files under `/var/lib/factory/state/locks/`, beside the log rather than in it, so a
start doesn't replay them. Several dispatchers on one bucket stay safe with them (only one
creates each generation of a lock); the kit runs one. A state written before this change loads
as it is: its lock records are skipped and its payloads dropped.

The dispatcher's metrics (`curl -s 127.0.0.1:9090/metrics` in a shell on the box) say whether the
state stays small: `factory_store_log_entries_past_snapshot` is what every start replays (it
drops to 0 when a sweep compacts, which it does once the log is 1000 entries past the newest
snapshot), `factory_store_last_compaction_timestamp_seconds` is when the newest snapshot was
written, and `factory_store_compaction_failures_total` counts the
compactions and maintenance runs that failed. A failed compaction is also logged at `ERROR`, with
the step and how far the log is past the snapshot:

```bash
aws logs tail /factory/prod --since 1d --log-stream-names factory --filter-pattern '{ $.level = "ERROR" }'
```

**Applying the memory change (once).** It changes the boot script, so the apply replaces the
instance (`user_data_replace_on_change`, as for a new image below). The new instance starts with
**empty state**: carrying the old state over would bring back what ran it out of memory. After
the apply, enroll the agents again (§8), and redeliver the GitHub webhooks sent from the apply
until the new instance is ready (as above).

**A shell on the box.** There is no SSH: use Session Manager.

```bash
aws ssm start-session --target "$(tofu output -raw instance_id)"
```

**The state.** It is on the box, in `/var/lib/factory/state`. Read it from a shell there, with the
`factory` in the running container:

```bash
sudo docker exec factory factory state tasks --state-url file:///var/lib/factory/state
```

**The old state bucket, from a laptop.** Assume `factory-state-readonly`: it may read the bucket
and nothing else. Your own principal needs `sts:AssumeRole` on it (an admin has it). Add a profile
to `~/.aws/config`:

```ini
[profile factory-state]
role_arn       = arn:aws:iam::<account>:role/factory-state-readonly
source_profile = <your profile>
region         = eu-west-2
```

```bash
AWS_PROFILE=factory-state AWS_REGION=eu-west-2 \
  ../../bin/factory state tasks --state-url "$(tofu output -raw bucket_state_url)"
```

`../../bin/factory` is the repo root's build; a `factory` from a release on your `PATH` works too.

**A new Amazon Linux image.** The instance ignores new images, so an apply for something else never
replaces it. Move to the latest one on purpose:

```bash
tofu apply -var aws_account_id=$ACCOUNT -replace=aws_instance.factory
```

The new instance starts with an empty disk, so **with empty state**: the old instance's tasks,
runs and history go with its root volume. We accept that for the PoC. The Elastic IP moves to it,
so the name stays. Caddy gets a new certificate. A changed `user_data.sh.tftpl` replaces the
instance the same way.

**Switching from the bucket (once).** The kit used to keep the state in the S3 bucket. The apply
that brings in the state on disk changes the boot script, so it replaces the instance. The old
instance is gone before the new one starts, so the bucket then holds its last state. To carry
that state over, copy it onto the new instance's disk once the apply is done (the command waits
for the instance's first boot to finish, so the dispatcher never starts on half a copy):

```bash
tofu apply -var aws_account_id=$ACCOUNT
aws ssm send-command --instance-ids "$(tofu output -raw instance_id)" \
  --document-name AWS-RunShellScript --parameters "commands=[\"cloud-init status --wait >/dev/null && systemctl stop factory && rm -rf /var/lib/factory/state && aws s3 sync $(tofu output -raw bucket_state_url) /var/lib/factory/state --region eu-west-2 && chown -R 65532:65532 /var/lib/factory && chmod -R go= /var/lib/factory/state && systemctl start factory\"]"
```

The `chmod` matters: `serve` refuses a state directory that group or others can read, and
`aws s3 sync` makes it 0755. GitHub webhooks sent from the apply until the copy is done are lost:
the new instance either misses them or records them in the state the copy replaces. Redeliver
them, as above. The copy is optional: skip it, and the dispatcher carries on with empty state.

## 10. The state bucket, explained

The dispatcher no longer runs on the bucket: it is only the state from before the switch (§9),
kept until we decide to remove it. Idle, it costs about $0.02 a month. `serve` checks none of
this. If you run the dispatcher on S3 without the kit, set it up the same way (`state.tf` and
`iam.tf` have the exact settings):

| Setting | Why |
|---|---|
| Block Public Access, all four settings | The state must never be public, whatever a later policy or ACL says. |
| Object ownership: bucket owner enforced | No ACLs: the account owns every object, and IAM alone decides access. |
| Default encryption: SSE-S3 (`AES256`) | Objects are encrypted at rest, with no key to manage. |
| Bucket policy: deny `s3:*` when `aws:SecureTransport` is `false` | No request without TLS, on the bucket and its objects. It grants nothing. |
| Versioning on | The guard against an accidental delete. The store never overwrites, so a version is kept only for what was deleted. |
| Lifecycle: noncurrent versions expire after 7 days | The sweeper's deletes don't pile up. |
| Lifecycle: expired delete markers are removed | Deletes don't leave markers that listing has to step over. |
| Lifecycle: incomplete multipart uploads are aborted after a day | No hidden storage from interrupted uploads. |
| No expiration of current objects | The dispatcher deletes its own log entries, under its retention. |
| Only the dispatcher's role writes | `s3:GetObject`, `s3:PutObject` and `s3:DeleteObject` on `<bucket>/factory/*`, and `s3:ListBucket` on the bucket with no prefix condition: S3 answers 404 for a missing key only to a caller with `ListBucket` on the bucket (else 403), and the bucket holds nothing but the state. |
| A read-only role | `s3:GetObject` and the same `s3:ListBucket`, for `factory state`. |
| The same region as the instance | Requests stay in-region and free of transfer charges. |

The dispatcher needs `AWS_REGION` set: `serve` refuses an `s3://` URL without it.

## 11. Testing the kit

The tests mock the AWS provider and only plan: they need no credentials and never reach AWS.

```bash
tofu init -backend=false
tofu test
```

CI runs `tofu fmt -check`, `tofu validate` and `tofu test` on every change under `deploy/aws/`.
Nothing applies the kit but a person, by hand.
