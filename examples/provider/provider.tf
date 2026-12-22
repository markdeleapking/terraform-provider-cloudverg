terraform {
  required_providers {
    cloudverg = {
      source  = "cloudverg.com/cloudverg/cloudverg"
      version = "~> 0.1"
    }
  }
}

# Install the provider first: see "Install" in the README.
# The API key is read from the CLOUDVERG_API_KEY environment variable.
provider "cloudverg" {}
