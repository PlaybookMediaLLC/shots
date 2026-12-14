# Atlas configuration for Shots PostgreSQL 16 migrations (ADR-0006).
# Uses Atlas Community features only — no ATLAS_CLOUD_TOKEN required.
#
# Usage (ensure Ariga Atlas CLI is on PATH, e.g. ~/go/bin/atlas):
#   atlas migrate hash     --env local
#   atlas migrate validate --env local
#   atlas migrate lint     --env ci --latest 1
#   atlas migrate hash     --env social_local
#   atlas migrate validate --env social_local

variable "dev_url" {
  type    = string
  default = "docker://postgres/16/dev?search_path=public"
}

variable "database_url" {
  type    = string
  default = ""
}

locals {
  dev_url             = getenv("ATLAS_DEV_URL") != "" ? getenv("ATLAS_DEV_URL") : var.dev_url
  product_url         = var.database_url != "" ? var.database_url : getenv("DATABASE_URL")
  social_database_url = var.database_url != "" ? var.database_url : (getenv("SOCIAL_DATABASE_URL") != "" ? getenv("SOCIAL_DATABASE_URL") : getenv("DATABASE_URL"))
}

lint {
  destructive {
    error = true
  }
  data_depend {
    error = true
  }
  incompatible {
    error = true
  }
  non_linear {
    error = true
  }
  concurrent_index {
    error = true
  }
}

# Product schema migrations (platformmigrations/sql)
env "local" {
  url = local.product_url
  dev = local.dev_url

  migration {
    dir = "file://platformmigrations/sql"
  }

  format {
    migrate {
      diff = "{{ sql . \"  \" }}"
    }
  }
}

env "ci" {
  url = local.product_url
  dev = local.dev_url

  migration {
    dir = "file://platformmigrations/sql"
  }

  lint {
    destructive {
      error = true
    }
    data_depend {
      error = true
    }
    incompatible {
      error = true
    }
    non_linear {
      error = true
    }
    concurrent_index {
      error = true
    }
  }
}

# Legacy social adapter migrations (internal/social/migrations)
env "social_local" {
  url = local.social_database_url
  dev = local.dev_url

  migration {
    dir = "file://internal/social/migrations"
  }

  format {
    migrate {
      diff = "{{ sql . \"  \" }}"
    }
  }
}

env "social_ci" {
  url = local.social_database_url
  dev = local.dev_url

  migration {
    dir = "file://internal/social/migrations"
  }

  lint {
    destructive {
      error = true
    }
    data_depend {
      error = true
    }
    incompatible {
      error = true
    }
    non_linear {
      error = true
    }
    concurrent_index {
      error = true
    }
  }
}
