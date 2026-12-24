variable "environment" {
  type = string
}

variable "domain_name_prefix" {
  type    = string
  default = ""
}

variable "ecs_service_task_count" {
  type    = number
  default = 1
}

variable "entra_enabled" {
  description = "Enable the Entra ID identity provider alongside Okta: adds the per-IdP ALB listener rules, flips /api/* off ALB OIDC to backend session validation, and injects the Entra + session env into the API task. Defaults to false so the secrets can be created and seeded (aws secretsmanager put-secret-value) before any auth wiring goes live. Flip to true only after ztmf_entra_oidc and ztmf_session_signing_key hold real values in the target account."
  type        = bool
  default     = false
}

variable "cloudfront_minimum_protocol_version" {
  description = "Viewer security policy on the CloudFront distribution, which sets the lowest TLS version a browser can use. TLSv1.3_2025 refuses TLS 1.2, so only TLS 1.3 is offered, which is where CloudFront's hybrid post-quantum key exchange is available. Clients still choose the key exchange. Set per environment in tfvars so the change can be held in dev before impl and prod."
  type        = string
  default     = "TLSv1.2_2021"
}

variable "alb_ssl_policy" {
  description = "Security policy on the internal ALB's HTTPS listener. It also decides the policy the ALB uses for its backend connections (the API targets), so a post-quantum listener policy is what makes the ALB to API hop hybrid. Set per environment in tfvars so a policy change can be checked in dev before impl and prod."
  type        = string
  default     = "ELBSecurityPolicy-TLS13-1-2-2021-06"
}

variable "alarm_notification_email" {
  description = "Email subscribed to the ztmf-alarms SNS topic for login/OIDC alerting. Empty (default) creates the topic and alarms without a subscription so they can land before a destination is finalized; set per-environment in tfvars. For a Slack/PagerDuty endpoint, swap the subscription protocol in monitoring-login-auth.tf."
  type        = string
  default     = ""
}

variable "kion_rotate_schedule_enabled" {
  description = "Enable the daily EventBridge schedule for ztmf-kion-key-rotate. Kion NAT allowlist is in place (CMS-Enterprise/ztmf-misc#174) and real rotation was validated end to end on 2026-04-22, so this defaults to true. Set to false only for temporary maintenance windows when rotation must be paused."
  type        = bool
  default     = true
}

variable "pr_env_enabled" {
  description = "Enable per-PR environment plumbing in this account (ztmf-misc#321): the /pr/* CloudFront behavior on the internal-ALB origin and the ztmf/ui ECR repo the PR frontend image is published to. Dev only; the pr-env root (infrastructure/pr-env) creates everything per PR."
  type        = bool
  default     = false
}

variable "pr_env_max_environments" {
  description = "Concurrent per-PR environment cap (ztmf-misc#344). The fleet alarm fires when more pr-env tasks than this run for 10 minutes. Recorded on the epic, ztmf-misc#321."
  type        = number
  default     = 10
}

variable "falcon_enabled" {
  description = "Run the CrowdStrike Falcon container sensor in every ztmf ECS task (api and ops). Adds the init container, wraps each container's entrypoint, raises task memory, lets the ops task reach the sensor image and the CrowdStrike cloud over 443, and grants the execution roles read on the FALCONCTL_OPTS parameter. That SSM SecureString, /crowdstrike/falconctl-opts/<cluster>, is created out of band and must exist before this is turned on. When false the task definitions are exactly as before."
  type        = bool
  default     = false
}

variable "falcon_image" {
  description = "Override for the Falcon container sensor image. Null takes the version pinned in modules/falcon-sensor, the one place to bump it for every task."
  type        = string
  default     = null
}

variable "decoder_ring_enabled" {
  description = "Show Decoder Ring's ARS controls on questions and in exports (ztmf-misc#511): an interface endpoint for Decoder Ring's PrivateLink endpoint service (named in the SSM parameter /ztmf/<env>/decoder-ring/endpoint-service) in the private subnets, and the DECODER_RING_* env on the API task. Decoder Ring's endpoint service (zt-decoder-ring#775) must exist first, or the apply fails. With it off the API hides the controls."
  type        = bool
  default     = false
}

variable "decoder_ring_nist_enabled" {
  description = "Show NIST SP 800-53 controls on non-CMS systems, read from the same Decoder Ring with catalog=nist (ztmf-misc#544). Applies only with decoder_ring_enabled; off leaves CMS systems as they are. Turn on once Decoder Ring serves catalog=nist (zt-decoder-ring#793) in this environment."
  type        = bool
  default     = false
}

variable "decoder_ring_ars_url" {
  description = "Decoder Ring's base URL, e.g. https://dev.decoderring.cloud.cms.gov. The API sends requests to the endpoint but keeps this host for TLS."
  type        = string
  default     = null

  validation {
    condition     = !var.decoder_ring_enabled || can(regex("^https://[a-z0-9.-]+$", var.decoder_ring_ars_url))
    error_message = "decoder_ring_ars_url must be an https URL with no path or trailing slash when decoder_ring_enabled is true."
  }
}

variable "decoder_ring_ars_public_url" {
  description = "Decoder Ring's URL as browsers reach it, for the \"View in Decoder Ring\" and export links. Null uses decoder_ring_ars_url."
  type        = string
  default     = null

  validation {
    condition     = var.decoder_ring_ars_public_url == null || can(regex("^https://[a-z0-9.-]+$", var.decoder_ring_ars_public_url))
    error_message = "decoder_ring_ars_public_url must be null or an https URL with no path or trailing slash."
  }
}
