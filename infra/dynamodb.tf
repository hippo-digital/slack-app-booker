resource "aws_dynamodb_table" "interviews" {
  name         = "${local.prefix}-interviews"
  billing_mode = var.dynamodb_billing_mode
  hash_key     = "id"

  attribute {
    name = "id"
    type = "S"
  }

  attribute {
    name = "source_channel_id"
    type = "S"
  }

  attribute {
    name = "scheduled_at"
    type = "S"
  }

  global_secondary_index {
    name            = "gsi_channel_scheduled"
    hash_key        = "source_channel_id"
    range_key       = "scheduled_at"
    projection_type = "ALL"
  }

  point_in_time_recovery {
    enabled = true
  }

  server_side_encryption {
    enabled = true
  }
}

resource "aws_dynamodb_table" "outcomes" {
  name         = "${local.prefix}-outcomes"
  billing_mode = var.dynamodb_billing_mode
  hash_key     = "interview_id"

  attribute {
    name = "interview_id"
    type = "S"
  }

  attribute {
    name = "outcome"
    type = "S"
  }

  attribute {
    name = "recorded_at"
    type = "S"
  }

  global_secondary_index {
    name            = "gsi_outcome"
    hash_key        = "outcome"
    range_key       = "recorded_at"
    projection_type = "ALL"
  }

  point_in_time_recovery {
    enabled = true
  }

  server_side_encryption {
    enabled = true
  }
}
