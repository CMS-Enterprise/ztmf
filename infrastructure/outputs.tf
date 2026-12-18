# Outputs for ZTMF Infrastructure

# NAT egress IP for Lambdas in this account. Source-system allowlists
# (Kion, etc.) need this address to permit outbound calls from the VPC.
output "lambda_static_ip" {
  description = "Static IP for Lambda outbound traffic; whitelist in upstream source systems (Kion, etc.)"
  value       = length(data.aws_eip.nat_gateway) > 0 ? data.aws_eip.nat_gateway[0].public_ip : "No NAT Gateway found"
  sensitive   = false
}

output "nat_gateway_id" {
  description = "ID of the NAT Gateway used by Lambdas in this account"
  value       = length(data.aws_nat_gateway.existing) > 0 ? data.aws_nat_gateway.existing[0].id : "No NAT Gateway found"
  sensitive   = false
}

# CloudFront distribution domain - the CNAME target for the env's
# domain_name (dev.ztmf.cms.gov, impl.ztmf.cms.gov, ztmf.cms.gov).
# Hand this value to the DNS team to create the CNAME record.
output "cloudfront_distribution_domain" {
  description = "CloudFront distribution domain name; CNAME target for the env's public domain (dev.ztmf.cms.gov / impl.ztmf.cms.gov / ztmf.cms.gov)"
  value       = aws_cloudfront_distribution.ztmf.domain_name
  sensitive   = false
}

output "cloudfront_distribution_id" {
  description = "CloudFront distribution ID; populate the env's CLOUDFRONT_DISTRIBUTION_ID GitHub secret with this"
  value       = aws_cloudfront_distribution.ztmf.id
  sensitive   = false
}

# Internal ALB DNS - not normally needed for external DNS, but useful
# for debugging direct ALB access from inside the VPC.
output "alb_dns_name" {
  description = "Internal ALB DNS name (private; only resolvable from inside the VPC)"
  value       = aws_lb.ztmf_api.dns_name
  sensitive   = false
}


# The per-PR environment deploy role, dev only. PR_ENV_ROLEARN in ztmf and
# ztmf-ui holds this value.
output "github_actions_pr_env_role_arn" {
  description = "ARN of the GitHub Actions role the PR environment workflows and the reaper assume (dev only)"
  value       = var.environment == "dev" ? module.github_actions_pr_env[0].role_arn : null
}

# Decoder Ring (ztmf-misc#511). Decoder Ring's /ztdr/<env>/ztmf-role-arn parameter holds the role ARN.
output "api_task_role_arn" {
  description = "ARN of the API task role, the identity Decoder Ring's mappings route accepts"
  value       = module.api_task.role_arn
}

output "decoder_ring_ars_dial_addr" {
  description = "The Decoder Ring endpoint address the API dials. Null when decoder_ring_enabled is false."
  value       = var.decoder_ring_enabled ? "${local.decoder_ring_ars_dial_host}:443" : null
}
