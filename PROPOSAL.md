# Proposal: `/booker` — Interview Booking & Analytics Slackbot

## 1. Overview & Goals

`/booker` is a lightweight Slackbot and Go backend for booking, listing, cancelling, and tracking technical interviews
directly from Slack, while capturing enough structured metadata to run trend analysis on interviewer outcomes.

### Core Requirements

- **Book interviews** by referencing Slack usernames, candidate initials, and a date/time, returning a unique booking
  ID.
- **List & filter interviews** by interviewer, date range, candidate initials, or outcome — with an option to export as
  **CSV**.
- **Cancel/remove interviews** by ID (soft-deleted for auditability).
- **Hidden audit metadata** automatically recorded on every entry (`created_at`, `created_by`, `source_channel`).
- **Outcome tracking** in a dedicated table to correlate interviewers with successful vs. unsuccessful interviews.
- **Simple, reasonably secure, ~$0/mo serverless architecture**: Go on **AWS Lambda**, **API Gateway HTTP API**, and
  **Amazon DynamoDB**, deployed via **OpenTofu**.

### Non-Goals (v1)

- Calendar integration (Google Calendar / Outlook) — can be added in v2.
- Storing full candidate PII (initials only to keep compliance/privacy simple).
- Full ATS workflow management.

---

## 2. Slack UX & Command Specification

> **Tip:** Enable Slack's **"Escape channels, users, and links"** setting on the `/booker` slash command. Slack will
> then send `<@U0123456|alice>` instead of raw `@alice`, giving the backend immutable Slack User IDs immediately
> (surviving display-name changes and avoiding extra Slack API lookups).

### Commands

| Action               | Usage                                               | Example                                                |
| :------------------- | :-------------------------------------------------- | :----------------------------------------------------- |
| **Book**             | `/booker @user1 [@user2 ...] <initials> <datetime>` | `/booker @alice @bob JD 2026-12-20T14:00`              |
| **List**             | `/booker list [flags]`                              | `/booker list --user @alice --from 2026-12-01 --csv`   |
| **Remove**           | `/booker remove <id>`                               | `/booker remove bk_7f3a9c`                             |
| **Record Outcome**   | `/booker outcome <id> <result> [notes]`             | `/booker outcome bk_7f3a9c pass Strong systems design` |
| **Stats (Optional)** | `/booker stats [--user @alice] [--from YYYY-MM-DD]` | `/booker stats --from 2026-01-01`                      |
| **Help**             | `/booker help`                                      | `/booker help`                                         |

### Details

- **Booking & removal visibility (`in_channel`)**: Adding a booking, removing/cancelling one, or recording an outcome
  posts a confirmation visibly in the workstream channel so the team has shared visibility.
- **Listing & stats visibility (`ephemeral`)**: `/booker list` (and `stats` / `help`) responds ephemerally so only the
  invoking user sees it, keeping channels clean.
- **Timezone handling**: Naive datetimes (without an explicit offset) are parsed as **`Europe/London`** (handling
  GMT/BST automatically), stored in **UTC** (`ISO-8601`), and displayed clearly in UK local time / UTC.
- **List flags**:
  - `--user @alice` — filter interviews involving a specific interviewer.
  - `--candidate JD` — filter by candidate initials.
  - `--from YYYY-MM-DD` / `--to YYYY-MM-DD` — date range filter.
  - `--outcome pass|fail|no_show|withdrew|cancelled|pending` — filter by outcome status.
  - `--csv` — generates a `.csv` file and uploads it privately to the invoking user's DM via Slack `files.uploadV2`
    (`files:write` + `im:write` bot scopes), cleanly supporting thousands of rows without posting to the channel.
- **Hidden metadata**: Automatically captured from Slack's slash command payload (`user_id`, `user_name`, `channel_id`,
  `channel_name`) plus server UTC timestamp — never required from the user and omitted from standard list views. Because
  each workstream uses its own private channel, `source_channel_id` / `source_channel_name` also enables per-workstream
  reporting out of the box.

---

## 3. System Architecture

```mermaid
flowchart LR
    Slack["Slack Workspace (/booker)"] -->|"HTTPS POST (Signed)"| APIGW["AWS API Gateway (HTTP API)"]
    APIGW --> Lambda["AWS Lambda (Go ARM64, provided.al2023)"]
    Lambda -->|"IAM Auth"| DDB1[("DynamoDB: booker_interviews")]
    Lambda -->|"IAM Auth"| DDB2[("DynamoDB: booker_outcomes")]
    Lambda -.->|"Fetch Secrets"| SSM["AWS SSM Parameter Store"]
    Lambda -.->|"Private CSV Upload"| SlackAPI["Slack Web API"]
```

### Architecture Decision: AWS Lambda + Amazon DynamoDB

- **100% AWS-native & serverless**: Runs entirely in your AWS account (`eu-west-2` London) with zero containers,
  servers, or third-party database accounts to manage.
- **Always Free / ~$0/month**: DynamoDB's Always Free Tier covers 25 GB of storage + 25 WCU/RCU (or pennies/month on
  On-Demand), and AWS Lambda's Always Free Tier covers 1M requests/month.
- **Fast enough for Slack's 3s timeout**: Go binaries on `provided.al2023` (ARM64) cold-start in ~50–100ms, and DynamoDB
  responds in single-digit milliseconds over native IAM auth (no connection pools or DB passwords).
- **Point-in-time recovery (PITR)**: Can be enabled on DynamoDB tables via OpenTofu for automatic continuous backups.

---

## 4. Database Schema (Amazon DynamoDB)

Two clean, purpose-built tables keep the data model straightforward and mirror the separation between bookings and
outcomes.

### Table 1: `booker_interviews`

- **Primary Key**: `id` (`S`) — e.g., `bk_7f3a9c`
- **GSI `gsi_channel_scheduled`**: Partition Key `source_channel_id` (`S`), Sort Key `scheduled_at` (`S`) — fast
  per-workstream chronological queries.

| Attribute             | Type | Notes                                                              |
| :-------------------- | :--- | :----------------------------------------------------------------- |
| `id`                  | `S`  | Partition key (short unique ID, e.g. `bk_7f3a9c`)                  |
| `candidate_initials`  | `S`  | Uppercased initials (e.g. `JD`)                                    |
| `scheduled_at`        | `S`  | ISO-8601 UTC (`2026-12-20T14:00:00Z`)                              |
| `interviewers`        | `L`  | List of maps: `[{"user_id": "U0123", "username": "alice"}, ...]`   |
| `interviewer_ids`     | `SS` | String set of Slack user IDs (simplifies filtering by interviewer) |
| `status`              | `S`  | `scheduled` or `cancelled`                                         |
| `created_at`          | `S`  | **Hidden** — ISO-8601 UTC timestamp                                |
| `created_by_user_id`  | `S`  | **Hidden** — Slack `user_id` of booker                             |
| `created_by_username` | `S`  | **Hidden** — Slack `user_name` snapshot                            |
| `source_channel_id`   | `S`  | **Hidden** — Slack `channel_id` (workstream)                       |
| `source_channel_name` | `S`  | **Hidden** — Slack `channel_name` snapshot                         |
| `deleted_at`          | `S`  | Optional — ISO-8601 UTC soft-delete timestamp                      |
| `deleted_by_user_id`  | `S`  | Optional — Slack `user_id` of remover                              |

### Table 2: `booker_outcomes`

- **Primary Key**: `interview_id` (`S`) — 1:1 link to `booker_interviews.id`
- **GSI `gsi_outcome`**: Partition Key `outcome` (`S`), Sort Key `recorded_at` (`S`) — fast lookup by outcome (`pass`,
  `fail`, etc.).

| Attribute              | Type | Notes                                                 |
| :--------------------- | :--- | :---------------------------------------------------- |
| `interview_id`         | `S`  | Partition key (references `booker_interviews.id`)     |
| `outcome`              | `S`  | `pass`, `fail`, `no_show`, `withdrew`, or `cancelled` |
| `notes`                | `S`  | Optional free-text notes                              |
| `recorded_at`          | `S`  | ISO-8601 UTC timestamp                                |
| `recorded_by_user_id`  | `S`  | Slack `user_id`                                       |
| `recorded_by_username` | `S`  | Slack `user_name` snapshot                            |
| `source_channel_id`    | `S`  | Slack `channel_id`                                    |

### Trend Analysis Approach

At low-to-moderate scale (hundreds to a few thousand interviews), the Go service reads the relevant items from
`booker_interviews` and `booker_outcomes` in milliseconds and aggregates per-interviewer metrics in memory:

- Total completed interviews (`pass` + `fail`)
- Passes, fails, no-shows, withdrawals, cancellations
- Pass rate (`passes / (passes + fails)`)
- Filterable by workstream (`source_channel_id`), interviewer (`@user`), or date range, exposed via `/booker stats`,
  `/booker list --csv`, and `GET /api/v1/analytics/interviewers`.

---

## 5. Go Backend API Design

A single Go binary (compiled for Linux ARM64 and wrapped with `aws-lambda-go-api-proxy` for API Gateway HTTP API v2)
serves both Slack's slash command webhook and a clean REST API.

### Endpoints

- `POST /slack/commands` — Receives Slack `/booker` form-encoded webhook, verifies signature, dispatches to subcommand
  handler.
- `GET /healthz` — Health check.
- `POST /api/v1/interviews` — Create booking.
- `GET /api/v1/interviews` — List/filter bookings (`?user=&candidate=&from=&to=&outcome=&format=json|csv`).
- `DELETE /api/v1/interviews/{id}` — Soft-delete/cancel booking.
- `PUT /api/v1/interviews/{id}/outcome` — Record or update interview outcome.
- `GET /api/v1/analytics/interviewers` — Aggregated pass/fail trend data per interviewer (JSON or CSV).

### Tech Stack (Minimal Dependencies)

- **Go 1.23+** using standard library `net/http` (Go 1.22+ enhanced routing).
- **AWS SDK v2**: `aws-sdk-go-v2/service/dynamodb` & `aws-sdk-go-v2/service/ssm`.
- **Lambda adapter**: `github.com/aws/aws-lambda-go` + `github.com/awslabs/aws-lambda-go-api-proxy/httpadapter` (so the
  exact same HTTP router runs locally via `go run` and on Lambda!).
- **Slack**: Minimal custom HMAC-SHA256 verifier + `net/http` client (or `github.com/slack-go/slack` for
  `conversations.open` + `files.uploadV2` private CSV uploads).

---

## 6. Security Model

Simple, practical security with low operational overhead:

1. **Slack Request Verification & Channel Trust**:
   - Validate `X-Slack-Signature` (HMAC-SHA256 with Slack Signing Secret) on every `/slack/commands` request.
   - Reject requests where `X-Slack-Request-Timestamp` is older than 5 minutes (replay protection).
   - Verify `team_id` matches your Slack workspace ID.
   - Access is scoped by Slack's invite-only private channels (one per workstream); users inside those channels are
     trusted to book, remove, and record outcomes.
2. **REST API Authentication**:
   - Protect `/api/v1/*` routes with a static Bearer API token (compared via `crypto/subtle.ConstantTimeCompare`) or AWS
     IAM auth on API Gateway. If `/api/v1/*` isn't needed externally, keep those routes disabled via config flag.
3. **Secrets Management**:
   - Store `SLACK_SIGNING_SECRET`, `SLACK_BOT_TOKEN`, and `API_TOKEN` in **AWS SSM Parameter Store (`SecureString`)**
     (fetched once on Lambda cold start and cached in memory).
   - Never commit secrets to Git or store plaintext values in OpenTofu files.
4. **Data & Storage Security**:
   - DynamoDB encryption at rest (AWS-managed KMS key) enabled by default.
   - Least-privilege Lambda IAM execution role scoped strictly to `booker_interviews`, `booker_outcomes` (and their
     GSIs), plus the `/booker/*` SSM parameter prefix.
   - Strict input validation (initials length/charset, valid ISO-8601 datetime, enum checks on outcomes).
   - Candidate PII minimized by storing **initials only**.
5. **Abuse / Noise Protection**:
   - API Gateway throttling (e.g., burst 20, rate 10 req/s).
   - Soft deletes preserve an audit trail of who booked and who cancelled.

---

## 7. Infrastructure as Code (OpenTofu)

All AWS resources managed via OpenTofu in `infra/` (targeting `eu-west-2` London):

```text
infra/
├── main.tf            # Provider & S3 remote state backend configuration
├── variables.tf       # Environment, region (eu-west-2), Slack team_id, zip path
├── outputs.tf         # API Gateway HTTPS invoke URL (for Slack App config)
├── dynamodb.tf        # booker_interviews & booker_outcomes tables + GSIs + PITR
├── secrets.tf         # SSM Parameter Store references (SecureString)
├── iam.tf             # Least-privilege Lambda execution role (DynamoDB + SSM + Logs)
├── lambda.tf          # Go ARM64 Lambda (provided.al2023) + CloudWatch Log Group
└── api_gateway.tf     # API Gateway HTTP API v2, routes, throttling, access logs
```

### Operational Defaults

- **Logs**: CloudWatch Log Groups with 30-day retention (avoiding unbounded log costs).
- **State**: Remote OpenTofu state in an S3 bucket with state locking.
- **Deployment**: Cross-compile `GOOS=linux GOARCH=arm64 go build -o bootstrap ./cmd/booker`, zip it, and deploy via
  `tofu apply` (or GitHub Actions).

---

## 8. Proposed Repository Structure

```text
slacker/
├── cmd/
│   └── booker/
│       └── main.go            # Entrypoint (runs as Lambda when AWS_LAMBDA_FUNCTION_NAME is set, else local HTTP)
├── internal/
│   ├── model/                 # Domain structs (Interview, Outcome, InterviewerStats)
│   ├── store/                 # DynamoDB repository + in-memory/mock store for fast unit tests
│   ├── slack/                 # Signature verification, command parser, Block Kit & DM CSV upload
│   └── api/                   # HTTP handlers & middleware
├── infra/                     # OpenTofu configuration
├── Makefile                   # Build, test, package Lambda zip, tofu plan/apply
└── PROPOSAL.md
```

---

## 9. Phased Implementation Plan

1. **Phase 1 — Core Domain & Store**: Go module setup, domain models, `Store` interface, DynamoDB implementation +
   in-memory test implementation, filtering, CSV generation, and interviewer trend analytics with unit tests.
2. **Phase 2 — Slack & REST Handlers**: Slash command parser (`/booker`, `list`, `remove`, `outcome`, `stats`), Slack
   HMAC verification, `Europe/London` -> UTC parsing, `in_channel` vs `ephemeral` responses, and private DM CSV upload.
3. **Phase 3 — Infrastructure (OpenTofu)**: DynamoDB tables & GSIs, SSM parameters, IAM role, ARM64 Go Lambda, and API
   Gateway HTTP API + `Makefile` build/deploy targets.
4. **Phase 4 — Slack App Setup & Verification**: Configure Slack App manifest (with
   *"Escape channels, users, and links"*, `commands`, `files:write`, `im:write`), test in a private workstream channel.

---

## 10. Finalized Decisions

- **Compute & Database**: **AWS Lambda** (Go ARM64 `provided.al2023`) + **API Gateway HTTP API** + **Amazon DynamoDB**
  (`booker_interviews` and `booker_outcomes` tables) in `eu-west-2` London (~$0/mo, 100% AWS-native).
- **Timezone**: Parse naive inputs as `Europe/London` (GMT/BST aware), store in UTC.
- **CSV delivery**: Upload `.csv` privately to the invoking user's DM via `files.uploadV2` (`files:write` + `im:write`
  bot scopes) to support large exports without leaking into the channel.
- **Access control & visibility**: Invite-only private channel per workstream (trust members in-channel). Booking,
  removal, and outcome updates post `in_channel`; `list` and `stats` stay `ephemeral`.
- **Outcome values**: `pass`, `fail`, `no_show`, `withdrew`, `cancelled`.
