terraform {
  required_version = ">= 1.10.0"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 5.0"
    }
  }

  # Uncomment to enable remote state in S3 with native S3 lockfile locking:
  # backend "s3" {
  #   bucket       = "your-tofu-state-bucket"
  #   key          = "slacker/booker/terraform.tfstate"
  #   region       = "eu-west-2"
  #   encrypt      = true
  #   use_lockfile = true
  # }
}

provider "aws" {
  region = var.aws_region

  default_tags {
    tags = {
      Project     = var.name_prefix
      Environment = var.environment
      ManagedBy   = "opentofu"
    }
  }
}

locals {
  prefix     = "${var.name_prefix}-${var.environment}"
  ssm_prefix = "/${var.name_prefix}/${var.environment}"
}
