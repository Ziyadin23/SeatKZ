# Deploying SeatKZ

This takes you from nothing to a live site on your own domain. Do the steps in order.

SeatKZ runs on one AWS server (2 GB of memory, ARM) with Docker Compose: Caddy with the
website, the `api` program (the website's API and the Telegram bot), the `notifier`
program, PostgreSQL and Redis. Terraform creates the server. After that, every push to
`main` that passes the tests is deployed by itself.
It costs about 20 US dollars a month ([details](#what-it-costs)).

```
push to main -> CI (tests) -> Deploy: build two images, push to ghcr.io
                                      -> ask the server, through AWS Systems Manager
server: pull images -> migrate the database -> start -> check the site
                                      -> if anything fails, start the previous version
every hour: database dump -> S3 (kept 14 days) ; no dump for 3 hours -> email to you
```

There is no SSH port and no AWS key stored in GitHub.

## What has and has not been tried

Tried on a laptop (with Podman and Docker Compose 2.40.3): building both images for both
kinds of processor, the production Compose file, HTTPS with Caddy's own certificate, the
security headers in a real browser including the ticket scanner, deploying, going back after
a broken version, backup and restore.

Terraform passes `validate` and its tests against a mock of AWS. Against
[moto](https://github.com/getmoto/moto), a program that imitates AWS, it has also created
everything from nothing except the budget, which moto doesn't know. It refused to destroy the
protected server and replaced a lost one. The server's first start has run in a container,
with downloads that fail and twice in a row.

Tried on GitHub: the tests, building both images and storing them there.

**Never run on real AWS:** `terraform apply` and `destroy`, the server's first start
(`infra/cloud-init.sh`), the IAM permissions, the GitHub login to AWS and the job that
deploys, Systems Manager, the Let's Encrypt certificate, the S3 upload, the alarm and budget
emails, and running the ARM images. Expect to fix something on the first try.
[When something goes wrong](#when-something-goes-wrong) lists where to look.

## Before you start

The commands are for Linux, macOS, or Windows with WSL. Install these, then check each:

| Tool | Install | Check | You should see |
|---|---|---|---|
| Git | your system's package manager | `git --version` | `git version 2...` |
| GitHub CLI | <https://cli.github.com> | `gh auth status` (after `gh auth login`) | `Logged in to github.com` |
| AWS CLI 2.32 or newer | <https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html> | `aws --version` | `aws-cli/2.32` or higher |
| Terraform 1.17 or newer | <https://developer.hashicorp.com/terraform/install> | `terraform version` | `Terraform v1.17...` |
| OpenSSL | usually there already | `openssl version` | `OpenSSL 3...` |

Run all commands from the repository's folder unless a step says otherwise.

## 1. The Telegram bot

1. In Telegram, open [@BotFather](https://t.me/BotFather) and send `/newbot`. Give it a
   name and a username ending in `bot`, for example `seatkz_events_bot`.
   **You should see** a token such as `123456789:AAE...`. It is a password. Keep it for
   step 8 and do not paste it anywhere else.
2. Still in @BotFather, open the BotFather mini app, choose your bot, then **Login
   Widget**. Under **Allowed URLs** add both, with your own domain:
   - `https://seatkz.example.com`
   - `https://seatkz.example.com/api/v1/auth/telegram/callback`

   **You should see** a **Client ID** and a **Client Secret** on the same screen. Keep both
   for step 8.

Use a different bot for your laptop: only one running `api` can receive a bot's messages.

## 2. The AWS account

1. Sign up at <https://aws.amazon.com>. When asked for a plan, choose the **Paid plan**. A
   "Free plan" account closes after six months or when its credits run out, and your site
   and its data go with it. New accounts get credits on either plan.
2. Sign in as the root user (your email), open the menu with your name, **Security
   credentials**, and under **Multi-factor authentication** add a device (an authenticator
   app). **You should see** the device listed. Do not create access keys.
3. Still as root: menu with your name, **Account**, **IAM user and role access to Billing
   information**, **Edit**, activate. Without this the budget step can be refused.
4. Open **IAM**, **Users**, **Create user**. Give it console access and attach the policies
   `AdministratorAccess` and `SignInLocalDevelopmentAccess` (for `aws login`). Then add MFA
   to this user too. From now on sign in as this user, not as root.

## 3. Log in from the command line

```bash
aws login
```

It asks for a region the first time: answer `eu-central-1` (Frankfurt). Your browser opens;
choose the user from step 2. Then:

```bash
aws sts get-caller-identity
```

**You should see** JSON with your account number and an ARN ending in `user/<your name>`.
The login lasts up to 12 hours. When a command says the credentials expired, run
`aws login` again. No key is written to your computer.

## 4. The domain

Buy a domain from any registrar, or use a subdomain of one you have, such as
`seatkz.example.com`. You point it at the server in step 7.

Don't take one that ends in `.kz` for this server.
[The law](https://old.adilet.zan.kz/rus/docs/Z1500000418) (article 56-1) wants sites with
such a name to be hosted in Kazakhstan, and this server stands in Frankfurt.

## 5. Put the code on GitHub

This step is done: the code is at <https://github.com/Ziyadin23/SeatKZ>, and every push to
**`main`** runs the tests there. It was done like this:

```bash
git branch -M main
gh repo create Ziyadin23/SeatKZ --public --source . --remote origin
# If the repository already exists, instead: git remote add origin https://github.com/Ziyadin23/SeatKZ.git
git push -u origin main
gh run watch
```

**You should see** the `CI` run pass. A `Deploy` run follows it (`gh run list` shows it).
It pushes the two images and skips its `Deploy` job, because AWS is not set up yet.

The server downloads the two images without a password, so they have to be public. Images
from a public repository are public from the start. Check it on these pages:

- <https://github.com/users/Ziyadin23/packages/container/package/seatkz-server>
- <https://github.com/users/Ziyadin23/packages/container/package/seatkz-web>

**You should see** `Public` next to the name of each. If not: **Package settings**, **Change
visibility**, **Public**. They hold nothing secret: the code is public already, and the
secrets are only on the server.

## 6. Create the server

GitHub identifies your repository by two numbers. Print them:

```bash
gh api repos/Ziyadin23/SeatKZ --jq '.owner.id, .id'
```

**You should see** two numbers: the owner's, then the repository's.

```bash
cd infra
cp terraform.tfvars.example terraform.tfvars
```

Open `terraform.tfvars` and fill in the domain, the bot's username (without `@`), your
email address, and the two numbers. The file is ignored by git. Then:

```bash
terraform init
terraform test
terraform apply
```

**You should see** `Success! 4 passed, 0 failed.` from the test, and from `apply` a list
ending in `Plan: 25 to add, 0 to change, 0 to destroy.` Read it, type `yes`, and after a
few minutes: `Apply complete!` followed by `server_ip`, `instance_id`, `region`,
`deploy_role_arn`, `backup_bucket` and `github_subject`.

- AWS sends an email with the subject **AWS Notification - Subscription Confirmation**.
  Click **Confirm subscription**, or the backup alarm cannot reach you.
- `infra/terraform.tfstate` is Terraform's memory of what it made. Keep it, and keep a copy
  somewhere private. It contains no secrets.
- The server installs Docker by itself in its first few minutes.

## 7. The DNS record

At your domain's registrar, add an **A record** for your name, with the value of
`server_ip` and a TTL of 300. Then check, with your own domain:

```bash
dig +short seatkz.example.com      # or: nslookup seatkz.example.com
```

**You should see** the same address as `terraform output server_ip`. It can take a few
minutes. Do not go on until it does: the certificate depends on it.

## 8. The secrets

From the repository's folder:

```bash
./infra/put-secrets.sh
```

It makes a random database password itself and asks for the bot token, the Client ID and
the Client Secret from step 1. What you paste is not shown.

**You should see** `stored DB_PASSWORD`, `stored TELEGRAM_BOT_TOKEN`,
`stored TELEGRAM_CLIENT_ID` and `stored TELEGRAM_CLIENT_SECRET`. They are now encrypted in
AWS Parameter Store. They are not in Terraform, in git, or in your shell history. (If you
chose another region, run `AWS_REGION=<region> ./infra/put-secrets.sh`.)

## 9. Tell GitHub about the server

```bash
cd infra
gh variable set AWS_DEPLOY_ROLE_ARN --body "$(terraform output -raw deploy_role_arn)"
gh variable set AWS_REGION --body "$(terraform output -raw region)"
gh variable set AWS_INSTANCE_ID --body "$(terraform output -raw instance_id)"
gh variable list
cd ..
```

**You should see** the three variables listed. None of them is a secret.

## 10. The first deployment

```bash
git fetch origin
gh workflow run deploy.yml -f version=$(git rev-parse origin/main)
gh run watch
```

**You should see** the `Deploy` job pass. Its step "Deploy through Systems Manager" ends
with:

```
==> <commit> is live
Result: Success
```

From now on, every push to `main` that passes CI is deployed like this. During each one the
site stops answering for a moment, about two seconds on a laptop, while Caddy restarts.

## 11. Check that it works

With your own domain:

```bash
curl -sI https://seatkz.example.com | head -1
curl -s https://seatkz.example.com/api/v1/config
curl -s -o /dev/null -w '%{http_code}\n' https://seatkz.example.com/healthz
```

**You should see** `HTTP/2 200`, then JSON with `"telegramLogin":true,"devLogin":false`,
then `404` (health checks are not public).

Then by hand: log in with Telegram, create a club and an event, register, send `/start` to
the bot, and open the event's scanner on a phone and allow the camera.

Last, the backup. Get a shell on the server ([how](#a-shell-on-the-server)) and run:

```bash
sudo bash /opt/seatkz/current/backup.sh
systemctl list-timers seatkz-backup.timer
```

**You should see** `backup: seatkz-<date>.dump, <size> bytes`, and a next run within the
hour. You may have had a `seatkz-backup-missing` alarm email after step 6, because there
was nothing to back up yet. An `OK` email follows the first backups.

---

# Running it

## A shell on the server

In the AWS console: **EC2**, **Instances**, tick `seatkz`, **Connect**, the **Session
Manager** tab, **Connect**. A terminal opens in the browser.

Or in your own terminal, after installing the
[Session Manager plugin](https://docs.aws.amazon.com/systems-manager/latest/userguide/session-manager-working-with-install-plugin.html):

```bash
aws ssm start-session --target "$(terraform -chdir=infra output -raw instance_id)"
```

## Reading logs

On the server:

```bash
sudo docker ps                                        # what runs, and since when
sudo docker logs --since 1h seatkzprod-api-1          # also: -notifier-1, -web-1, -postgres-1, -redis-1
sudo docker logs -f seatkzprod-api-1                  # follow; Ctrl+C stops
sudo journalctl -u seatkz-backup.service --since today
sudo ls /opt/seatkz/                                  # failed-<commit>.log after a failed deployment
sudo cat /var/log/cloud-init-output.log               # the server's first start
```

The bot is part of `api`, so what it did, and what went wrong with Telegram, is in that
program's log. Each program keeps at most 50 MB of logs. The logs of a container are lost
when a new version replaces it; only the logs of a failed deployment are saved to a file.

## Going back to an earlier version

A deployment that fails goes back by itself. To go back on purpose, choose a commit that
passed CI. Only those have images; a commit in the middle of a push does not.

```bash
gh run list --workflow ci.yml --branch main --status success --limit 10 \
  --json headSha,displayTitle --jq '.[] | .headSha + "  " + .displayTitle'
gh workflow run deploy.yml -f version=<the long id from that list>
gh run watch
```

**You should see** `==> <commit> is live`. The next push to `main` deploys the newest code
again, so also revert the bad commit (`git revert`).

**This does not undo migrations.** Read the next section.

## Writing a migration

A deployment runs the new migrations while the **old** programs are still serving, and
going back never undoes them. So every migration must work with both the old code and the
new:

- Adding a table, or a column that is nullable or has a default, is fine.
- To rename or remove a column, take two releases. First ship code that no longer uses it
  (and, for a rename, writes both). Remove the old column in a later release.
- A new constraint must hold for the rows the old code still writes.
- Keep it short. A statement in a request gives up after 10 seconds, so a migration that
  locks a table for longer makes requests fail.

If a migration has done damage, write a new migration that repairs it, or restore a backup.

## Restoring a backup

On the server:

```bash
sudo bash /opt/seatkz/current/restore.sh                                   # lists the backups
sudo bash /opt/seatkz/current/restore.sh seatkz-20261223T170000Z.dump      # use a name from the list
```

**You should see** `==> Loading ...`, `==> Swapping it in`, `==> The database from before is
kept as seatkz_before_...` and `==> Restored.` The backup is loaded beside the live database
first, so a damaged file changes nothing. The programs stop only for the swap.

**Everything since that backup is gone**, including seats given after it. The database from
before the restore is kept; the last lines show how to delete it once you are sure.

To undo a restore, or if it stopped with an error after naming the old database, make a
file from that database and restore it, using the name it printed:

```bash
sudo docker exec seatkzprod-postgres-1 pg_dump -Fc -U seatkz seatkz_before_... | sudo tee /opt/seatkz/undo.dump >/dev/null
sudo bash /opt/seatkz/current/restore.sh /opt/seatkz/undo.dump
sudo rm /opt/seatkz/undo.dump
```

## If the server is lost

The data is in the hourly dumps in S3, and on the server's disk, which survives even if the
server is terminated. To make a new server:

```bash
cd infra
aws ec2 modify-instance-attribute --instance-id "$(terraform output -raw instance_id)" --no-disable-api-termination
terraform apply -replace=aws_instance.server
gh variable set AWS_INSTANCE_ID --body "$(terraform output -raw instance_id)"
cd ..
gh workflow run deploy.yml -f version=$(git rev-parse origin/main)
```

Skip the first `aws` command if the server no longer exists. The address stays the same.
When the deployment has passed, restore the newest backup **from before the loss**. The old
disk stays under **EC2**, **Volumes** and costs money until you delete it.

## Changing a leaked secret

Change it at its source first, store the new one, and deploy the running version again.
Only the programs that use it restart.

| Secret | Get a new one | Store it |
|---|---|---|
| Bot token | @BotFather: `/revoke`, choose the bot | `./infra/put-secrets.sh TELEGRAM_BOT_TOKEN` |
| Login client secret | @BotFather mini app, your bot, **Login Widget** (Telegram's documentation does not say how to reset it; if you find no way, ask [@BotSupport](https://t.me/BotSupport)) | `./infra/put-secrets.sh TELEGRAM_CLIENT_SECRET` |
| Database password | made for you | `./infra/put-secrets.sh DB_PASSWORD` |

```bash
gh workflow run deploy.yml -f version=$(git rev-parse origin/main)
gh run watch
```

**You should see** `stored ...`, then a passing deployment. A new database password restarts
PostgreSQL, so requests fail for a few seconds.

If a secret got into git, changing it is what protects you. Deleting the commit does not.

## Keeping it up to date

- **Deploy at a quiet moment**, not while an event is being rushed. Before the API stops, it
  finishes what it has in hand. Usually that takes a second. After a rush in the bot it can
  take 30, because the messages go out at the pace Telegram accepts. Meanwhile a request to
  the website waits up to 15 seconds and then gets an error.
- **Ubuntu** installs security updates by itself. If one needs a restart, the server
  restarts at 3 in the morning in Almaty (22:00 UTC). The site is away for a minute or two
  and starts again by itself.
- **PostgreSQL and Redis** patch releases: on the server `sudo docker pull postgres:17-alpine`
  and `sudo docker pull redis:7-alpine`, then deploy the running version again.
- **Go, Node, Caddy, Alpine and the libraries**: once a month Dependabot opens pull requests
  with the new versions. Merge them when CI is green.
- **Known security holes**: the *Weekly check* on GitHub looks for them on Mondays, and an
  e-mail tells you if it fails. GitHub pauses it after 60 days without activity in the
  repository. The *Actions* tab says so and has a button to start it again.
- **A setting that is not secret** (domain, bot username): change `terraform.tfvars`, run
  `terraform apply`, then deploy again. A new domain also needs a DNS record and new Allowed
  URLs in @BotFather.
- **Another size of server**: change `instance_type` and apply. It stops and starts; the
  data stays. Memory is not what limits this one: on a laptop all five containers together
  used less than 150 MB while 1,000 people pressed Register in the bot. Half the size
  (`t4g.micro`, 1 GB) costs half as much, but hasn't been tried.

## What it costs

Frankfurt, on-demand prices as of December 2026, per month of 730 hours:

| Item | Price | Per month |
|---|---|---|
| Server, t4g.small | $0.0192 per hour | $14.02 |
| Public IPv4 address | $0.005 per hour | $3.65 |
| Disk, 20 GB gp3 | $0.0952 per GB | $1.90 |
| Backups in S3, parameters, alarm, email, budget | | under $0.10 |
| **Total** | | **about $19.60**, plus tax |

The domain is paid separately, once a year. The budget sends an email when a month passes
80% of 30 dollars, or is forecast to pass 30. It only warns. It counts what things cost even
while free credits are paying. A t4g server that is very busy for hours on end can cost a
little extra for processor time.

## When something goes wrong

| You see | Likely reason and what to do |
|---|---|
| `Not authorized to perform sts:AssumeRoleWithWebIdentity` | The two numbers in `terraform.tfvars` are wrong, or the workflow was run from another branch. Compare `terraform output github_subject` with step 6. `gh api repos/Ziyadin23/SeatKZ/actions/oidc/customization/sub` shows whether GitHub uses the numbers (`use_immutable_subject`). |
| `docker: command not found` on the server, or no backup timer | The first start did not finish. `sudo tail -50 /var/log/cloud-init-output.log` shows where it stopped. Run it again, which does no harm: `sudo bash /var/lib/cloud/instance/user-data.txt` |
| `InvalidInstanceId` from `SendCommand` | The server has not reported to Systems Manager yet (wait five minutes), or `AWS_INSTANCE_ID` is old. |
| `could not fetch the images` or `manifest unknown` | The packages are not public (step 5), or that commit's images were never pushed. |
| `... is missing: run infra/put-secrets.sh` | Step 8, in the same region as the server. |
| `https://<domain> does not answer` | The DNS record does not point at the server. `sudo docker logs seatkzprod-web-1` shows why there is no certificate. |
| `there is no other version to go back to` | The first deployment failed. Read `/opt/seatkz/failed-<commit>.log`, fix, deploy again. |
| `EntityAlreadyExists` for the OpenID Connect provider | Your account already has one for GitHub. In `infra/`: `terraform import aws_iam_openid_connect_provider.github "arn:aws:iam::$(aws sts get-caller-identity --query Account --output text):oidc-provider/token.actions.githubusercontent.com"` |
| The website works but the bot does not answer | `sudo docker logs seatkzprod-api-1 2>&1 \| grep 'telegram client'`. `unauthorized`: the bot token is wrong. `conflict`: another program is receiving this bot's messages. |
| Students get no messages, and the notifier's log says `OOM command not allowed` | Redis is full, so it neither takes new messages nor gives out old ones. Seats still work, and what it refused waits in PostgreSQL. Raise `--maxmemory` in `deploy/compose.yml` and push. |
| Email: `seatkz-backup-missing` | `sudo journalctl -u seatkz-backup.service` and `sudo systemctl status seatkz-backup.timer`. |

## Shutting everything down

This deletes the database and the backups. The first commands keep a last copy on your
computer. It holds students' names, so keep it private.

```bash
cd infra
bucket=$(terraform output -raw backup_bucket)
aws s3 sync "s3://$bucket" ./last-backups                 # you should see: download: s3://...
aws ec2 modify-instance-attribute --instance-id "$(terraform output -raw instance_id)" --no-disable-api-termination
aws s3 rm "s3://$bucket" --recursive                      # you should see: delete: s3://...
terraform destroy                                         # type yes; ends with: Destroy complete!
```

The server's disk and the secrets are not Terraform's, so delete them yourself:

```bash
aws ec2 describe-volumes --filters Name=tag:Name,Values=seatkz --query 'Volumes[].VolumeId' --output text
aws ec2 delete-volume --volume-id vol-...                 # each id printed above; prints nothing
aws ssm delete-parameters --names /seatkz/secret/DB_PASSWORD /seatkz/secret/TELEGRAM_BOT_TOKEN \
  /seatkz/secret/TELEGRAM_CLIENT_ID /seatkz/secret/TELEGRAM_CLIENT_SECRET   # lists DeletedParameters
gh variable delete AWS_DEPLOY_ROLE_ARN && gh variable delete AWS_REGION && gh variable delete AWS_INSTANCE_ID
```

If `destroy` stops with `BucketNotEmpty`, an hourly backup arrived in between: run the
last two commands again.

Then remove the DNS record, and delete the two packages on GitHub if you want. A day later,
look at **Billing**, **Bills**: nothing new should be adding up.
