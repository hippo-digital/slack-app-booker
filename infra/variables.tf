variable "aws_region" {
  description = "AWS region to deploy resources into."
  type        = string
  default     = "eu-west-2"
}

variable "environment" {
  description = "Deployment environment name (e.g. dev, prod)."
  type        = string
  default     = "prod"
}

variable "name_prefix" {
  description = "Resource name prefix."
  type        = string
  default     = "booker"
}

variable "slack_team_id" {
  description = "Optional Slack workspace team_id (T...) to restrict slash command requests."
  type        = string
  default     = ""
}

variable "lambda_zip_path" {
  description = "Path to the packaged Lambda deployment zip (built via `mise run build-lambda`)."
  type        = string
  default     = "../dist/booker-lambda.zip"
}

variable "enable_rest_api" {
  description = "Whether to expose the Bearer-authenticated /api/v1/* REST endpoints on API Gateway."
  type        = bool
  default     = false
}

variable "log_retention_days" {
  description = "CloudWatch Logs retention period in days."
  type        = number
  default     = 30
}

variable "dynamodb_billing_mode" {
  description = "DynamoDB billing mode (PAY_PER_REQUEST or PROVISIONED)."
  type        = string
  default     = "PAY_PER_REQUEST"
}
