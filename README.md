# `/booker` — Interview Booking & Analytics Slackbot

A lightweight Go Slackbot running on **AWS Lambda** (ARM64) behind **API Gateway HTTP API** and backed by
**Amazon DynamoDB**, deployed with **OpenTofu**.

See [PROPOSAL.md](PROPOSAL.md) for the full architecture and schema design.

## Commands

| Command                                                                                                                                                                              | Visibility                  | Description                                                              |
| :----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | :-------------------------- | :----------------------------------------------------------------------- |
| `/booker @alice @bob JD 2026-12-20T14:00`                                                                                                                                            | In-channel                  | Book an interview (naive times parsed as `Europe/London`, stored in UTC) |
| `/booker list [--user @alice] [--candidate JD] [--from YYYY-MM-DD] [--to YYYY-MM-DD] [--outcome pass\|fail\|no_show\|withdrew\|cancelled\|pending] [--all] [--all-channels] [--csv]` | Ephemeral (CSV sent via DM) | List or export interviews                                                |
| `/booker remove <id>`                                                                                                                                                                | In-channel                  | Soft-delete/cancel a booking by ID                                       |
| `/booker outcome <id> <pass\|fail\|no_show\|withdrew\|cancelled> [notes]`                                                                                                            | In-channel                  | Record an interview outcome                                              |
| `/booker stats [--user @alice] [--from YYYY-MM-DD] [--to YYYY-MM-DD] [--all-channels] [--csv]`                                                                                       | Ephemeral (CSV sent via DM) | Interviewer pass/fail trend summary                                      |
| `/booker help`                                                                                                                                                                       | Ephemeral                   | Show usage                                                               |

## Local Development

```bash
# Install pinned Go & OpenTofu versions
mise install

# Run unit tests (with race detector)
mise run test

# Run locally on :8080 (uses in-memory store when INTERVIEWS_TABLE is unset)
SLACK_SIGNING_SECRET=dev-secret API_TOKEN=dev-token mise run run
```

## Deploy to AWS (`eu-west-2`)

1. **Build the ARM64 Lambda zip:**

   ```bash
   mise run build-lambda
   ```

2. **Provision infrastructure with OpenTofu:**

   ```bash
   cd infra
   tofu init
   tofu apply -var="slack_team_id=T01234567"
   ```

   Note the `slack_command_url` and `ssm_parameter_names` outputs.

3. **Create the Slack App:**
   - Go to <https://api.slack.com/apps> -> **Create New App** -> **From an app manifest**.
   - Paste [slack-manifest.yaml](slack-manifest.yaml) and replace `url` with the `slack_command_url` output.
   - Install the app to your workspace and invite `@Booker` to each private workstream channel.

4. **Store Slack secrets in AWS SSM Parameter Store (never in Git/OpenTofu):**

   ```bash
   aws ssm put-parameter --region eu-west-2 --name "/booker/prod/slack_signing_secret" --type SecureString --value "<signing-secret>" --overwrite
   aws ssm put-parameter --region eu-west-2 --name "/booker/prod/slack_bot_token"      --type SecureString --value "<xoxb-bot-token>" --overwrite
   ```

   *(If you enabled `enable_rest_api = true`, also set `/booker/prod/api_token`.)*

## CI/CD via GitHub Actions OIDC

To deploy automatically from GitHub Actions without static AWS keys:

1. Bootstrap the AWS OIDC role once:

   ```bash
   GITHUB_REPO="hippo-digital/booker" ./setup/create_aws_role.sh
   ```

2. Add the printed `AWS_ROLE_ARN` as a GitHub Repository Secret (and optionally `SLACK_TEAM_ID` as a Repository
   Variable).

3. Uncomment the S3 remote state backend in [infra/main.tf](infra/main.tf) so CI and local runs share OpenTofu state.

4. Pull requests run tests + `tofu plan` (commented on the PR); pushes to `main` build the Lambda zip and run
   `tofu apply`.
