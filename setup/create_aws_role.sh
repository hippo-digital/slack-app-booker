#!/usr/bin/env bash
set -euo pipefail

# Bootstrap an AWS IAM Role for GitHub Actions OIDC (zero long-lived AWS keys).
# Override defaults via env vars if needed:
#   GITHUB_REPO="hippo-digital/slacker" ./setup/create_aws_role.sh

AWS_REGION="${AWS_REGION:-eu-west-2}"
GITHUB_REPO="${GITHUB_REPO:-hippo-digital/slacker}"
GITHUB_SUB="${GITHUB_SUB:-repo:${GITHUB_REPO}:*}"
ROLE_NAME="${ROLE_NAME:-hippo-slacker-github-actions-role}"
POLICY_NAME="${POLICY_NAME:-hippo-slacker-opentofu-policy}"

ACCOUNT_ID=$(aws sts get-caller-identity --query Account --output text)
echo "Setting up GitHub Actions OIDC Role in account ${ACCOUNT_ID} (${AWS_REGION}) for ${GITHUB_REPO}"

# 1. Ensure GitHub OIDC Identity Provider exists
PROVIDER_ARN="arn:aws:iam::${ACCOUNT_ID}:oidc-provider/token.actions.githubusercontent.com"
if ! aws iam get-open-id-connect-provider --open-id-connect-provider-arn "$PROVIDER_ARN" >/dev/null 2>&1; then
  echo "Creating GitHub OIDC Provider..."
  aws iam create-open-id-connect-provider \
    --url "https://token.actions.githubusercontent.com" \
    --client-id-list "sts.amazonaws.com" \
    --thumbprint-list "1b511abead59c6ce207077c0bf0e0043b1382612" >/dev/null
else
  echo "GitHub OIDC Provider already exists."
fi

# 2. Trust Policy scoped to this GitHub repository
TMP_DIR=$(mktemp -d)
trap 'rm -rf "$TMP_DIR"' EXIT

cat > "${TMP_DIR}/trust-policy.json" <<EOF
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Principal": {
        "Federated": "${PROVIDER_ARN}"
      },
      "Action": "sts:AssumeRoleWithWebIdentity",
      "Condition": {
        "StringEquals": {
          "token.actions.githubusercontent.com:aud": "sts.amazonaws.com"
        },
        "StringLike": {
          "token.actions.githubusercontent.com:sub": "${GITHUB_SUB}"
        }
      }
    }
  ]
}
EOF

# 3. Create IAM Role
echo "Creating IAM Role: ${ROLE_NAME}..."
aws iam create-role \
  --role-name "$ROLE_NAME" \
  --assume-role-policy-document "file://${TMP_DIR}/trust-policy.json" >/dev/null

# 4. Scoped OpenTofu & deploy permissions for slacker (Lambda + DynamoDB + API Gateway + SSM + S3 state)
cat > "${TMP_DIR}/tofu-policy.json" <<EOF
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "SlackerOpenTofuDeploy",
      "Effect": "Allow",
      "Action": [
        "lambda:*",
        "apigateway:*",
        "dynamodb:*",
        "ssm:*",
        "iam:*",
        "logs:*",
        "s3:*"
      ],
      "Resource": "*"
    }
  ]
}
EOF

echo "Creating IAM Policy: ${POLICY_NAME}..."
POLICY_ARN=$(aws iam create-policy \
  --policy-name "$POLICY_NAME" \
  --policy-document "file://${TMP_DIR}/tofu-policy.json" \
  --query 'Policy.Arn' --output text)

echo "Attaching policy to role..."
aws iam attach-role-policy \
  --role-name "$ROLE_NAME" \
  --policy-arn "$POLICY_ARN"

ROLE_ARN="arn:aws:iam::${ACCOUNT_ID}:role/${ROLE_NAME}"
echo "------------------------------------------------------"
echo "Role created: ${ROLE_ARN}"
echo ""
echo "Add these GitHub repository secrets/variables:"
echo "  Secret   AWS_ROLE_ARN   = ${ROLE_ARN}"
echo "  Variable SLACK_TEAM_ID  = <your Slack T... workspace ID> (optional)"
echo "------------------------------------------------------"
