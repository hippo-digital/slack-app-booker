resource "aws_cloudwatch_log_group" "lambda" {
  name              = "/aws/lambda/${local.prefix}"
  retention_in_days = var.log_retention_days
}

resource "aws_lambda_function" "booker" {
  function_name    = local.prefix
  role             = aws_iam_role.lambda.arn
  runtime          = "provided.al2023"
  handler          = "bootstrap"
  architectures    = ["arm64"]
  memory_size      = 128
  timeout          = 10
  filename         = var.lambda_zip_path
  source_code_hash = filebase64sha256(var.lambda_zip_path)

  environment {
    variables = merge(
      {
        INTERVIEWS_TABLE               = aws_dynamodb_table.interviews.name
        OUTCOMES_TABLE                 = aws_dynamodb_table.outcomes.name
        SLACK_TEAM_ID                  = var.slack_team_id
        SLACK_SIGNING_SECRET_SSM_PARAM = aws_ssm_parameter.slack_signing_secret.name
        SLACK_BOT_TOKEN_SSM_PARAM      = aws_ssm_parameter.slack_bot_token.name
      },
      var.enable_rest_api ? {
        API_TOKEN_SSM_PARAM = aws_ssm_parameter.api_token[0].name
      } : {}
    )
  }

  depends_on = [
    aws_cloudwatch_log_group.lambda,
    aws_iam_role_policy_attachment.lambda_basic,
    aws_iam_role_policy.lambda_app,
  ]
}
