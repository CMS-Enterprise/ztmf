# specific to ztmf dev account
environment            = "dev"
domain_name_prefix     = "dev."
ecs_service_task_count = 1
# job_code = "ZTMF_SCORING_USER"

# Entra dual-IdP. Both secrets (ztmf_entra_oidc, ztmf_session_signing_key) are
# seeded and verified in the dev account, so flipping this to true adds the
# per-IdP ALB rules, moves /api/* off ALB OIDC to backend session validation,
# and injects the Entra + session env into the API task. Okta login is
# unchanged. Activates the dormant infra from #341 for the dev Entra pilot.
entra_enabled = true


# Login/OIDC alarm routing. Subscribes this address to the ztmf-alarms SNS topic.
# A shared inbox rather than an individual, so paging never depends on one
# person being reachable. AWS sends a subscription confirmation email that has
# to be clicked once before anything is delivered, and changing this address
# replaces the subscription, so an edit here means confirming again.
alarm_notification_email = "ISPGZeroTrust@cms.hhs.gov"

# TLS 1.3 only at the CloudFront edge. Dev went first and held for
# a week before impl and prod were set the same way.
cloudfront_minimum_protocol_version = "TLSv1.3_2025"

# Post-quantum FIPS policy on the internal ALB listener. Its
# backend policy offers hybrid ML-KEM to the API targets. Dev went first and
# showed hop=alb on X25519MLKEM768 before impl and prod were set the same way.
alb_ssl_policy = "ELBSecurityPolicy-TLS13-1-2-Res-FIPS-PQ-2025-09"

# TLS cert rotation Lambda
# ACM ARN sourced from SSM Parameter Store /ztmf/dev/cert-rotation/acm-arn
enable_cert_rotation_lambda = true
cert_rotation_prefix        = "dev"
cert_rotation_domain        = "dev.ztmf.cms.gov"

# Per-PR environments (ztmf-misc#321) live under dev.ztmf.cms.gov/pr/<repo>/<n>/.
pr_env_enabled = true

# CrowdStrike Falcon container sensor in every ECS task.
falcon_enabled = true

# Decoder Ring's ARS controls on questions and in exports, over PrivateLink
# (ztmf-misc#511). Needs /ztmf/dev/decoder-ring/endpoint-service, seeded from
# Decoder Ring's dev apply (zt-decoder-ring#775), before this applies.
decoder_ring_enabled = true
decoder_ring_ars_url = "https://dev.decoderring.cloud.cms.gov"
# NIST controls on non-CMS systems (ztmf-misc#544); shows nothing until Decoder
# Ring serves catalog=nist in dev (zt-decoder-ring#805).
decoder_ring_nist_enabled = true
