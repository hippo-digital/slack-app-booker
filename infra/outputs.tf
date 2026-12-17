output "api_base_url" {
  description = "Base HTTPS invoke URL for the HTTP API Gateway."
  value       = aws_apigatewayv2_stage.default.invoke_url
}

output "slack_command_url" {
  description = "URL to configure as the Request URL for the /booker slash command in Slack."
  value       = "${trimsuffix(aws_apigatewayv2_stage.default.invoke_url, "/")}/slack/commands"
}

output "interviews_table_name" {
  description = "DynamoDB table name for interview bookings."
  value       = aws_dynamodb_table.interviews.name
}

output "outcomes_table_name" {
  description = "DynamoDB table name for interview outcomes."
  value       = aws_dynamodb_table.outcomes.name
}

output "ssm_parameter_names" {
  description = "SSM SecureString parameter paths to populate out-of-band with real secrets."
  value = compact([
    aws_ssm_parameter.slack_signing_secret.name,
    aws_ssm_parameter.slack_bot_token.name,
    var.enable_rest_api ? aws_ssm_parameter.api_token[0].name : "",
  ])
}
