terraform {
  required_providers {
    cloudverg = {
      source  = "markdeleapking/cloudverg"
      version = "~> 0.1"
    }
  }
}

# The API key is read from the CLOUDVERG_API_KEY environment variable.
provider "cloudverg" {}
