# Placeholder SecureString parameters. Populate real values out-of-band via AWS CLI:
#   aws ssm put-parameter --name "/booker/prod/slack_signing_secret" --type SecureString --value "<secret>" --overwrite
#   aws ssm put-parameter --name "/booker/prod/slack_bot_token"      --type SecureString --value "<xoxb-...>" --overwrite

resource "aws_ssm_parameter" "slack_signing_secret" {
  name        = "${local.ssm_prefix}/slack_signing_secret"
  description = "Slack App Signing Secret for verifying /booker webhooks"
  type        = "SecureString"
  value       = "CHANGE_ME"

  lifecycle {
    ignore_changes = [value]
  }
}

resource "aws_ssm_parameter" "slack_bot_token" {
  name        = "${local.ssm_prefix}/slack_bot_token"
  description = "Slack Bot Token (xoxb-...) for private DM CSV uploads"
  type        = "SecureString"
  value       = "CHANGE_ME"

  lifecycle {
    ignore_changes = [value]
  }
}

resource "aws_ssm_parameter" "api_token" {
  count       = var.enable_rest_api ? 1 : 0
  name        = "${local.ssm_prefix}/api_token"
  description = "Bearer token protecting /api/v1/* endpoints"
  type        = "SecureString"
  value       = "CHANGE_ME"

  lifecycle {
    ignore_changes = [value]
  }
}
