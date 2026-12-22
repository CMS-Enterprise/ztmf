// Decoder Ring's ARS controls over PrivateLink (ztmf-misc#511). Decoder Ring's
// side, the endpoint service, is zt-decoder-ring#775 and must exist first.

// Decoder Ring's endpoint service name, from its ztmf_endpoint_service_name output.
// Seeded per environment like /ztmf/<env>/cert-rotation/acm-arn (README, Required SSM Parameters).
data "aws_ssm_parameter" "decoder_ring_endpoint_service" {
  count = var.decoder_ring_enabled ? 1 : 0
  name  = "/ztmf/${var.environment}/decoder-ring/endpoint-service"

  lifecycle {
    postcondition {
      condition     = can(regex("^com\\.amazonaws\\.vpce\\.[a-z0-9-]+\\.vpce-svc-[0-9a-f]+$", self.insecure_value))
      error_message = "/ztmf/${var.environment}/decoder-ring/endpoint-service must hold a service name like com.amazonaws.vpce.us-east-1.vpce-svc-0123456789abcdef0."
    }
  }
}

data "aws_vpc_endpoint_service" "decoder_ring_ars" {
  count        = var.decoder_ring_enabled ? 1 : 0
  service_name = data.aws_ssm_parameter.decoder_ring_endpoint_service[0].insecure_value
}

locals {
  // One private subnet in each zone the service offers; an endpoint takes one subnet per zone.
  decoder_ring_endpoint_subnet_ids = var.decoder_ring_enabled ? [
    for az, ids in {
      for s in data.aws_subnet.private : s.availability_zone => s.id...
      if contains(data.aws_vpc_endpoint_service.decoder_ring_ars[0].availability_zones, s.availability_zone)
    } : sort(ids)[0]
  ] : []

  // The regional name: the zonal ones end their first label with the zone, e.g. -us-east-1a.
  decoder_ring_ars_dial_host = var.decoder_ring_enabled ? one([
    for e in aws_vpc_endpoint.decoder_ring_ars[0].dns_entry : e.dns_name
    if !can(regex("^[^.]+-[a-z]{2}(-gov)?-[a-z]+-[0-9][a-z]\\.", e.dns_name))
  ]) : null

  decoder_ring_api_env = var.decoder_ring_enabled ? [
    { name = "DECODER_RING_ARS_URL", value = var.decoder_ring_ars_url },
    { name = "DECODER_RING_ARS_PUBLIC_URL", value = coalesce(var.decoder_ring_ars_public_url, var.decoder_ring_ars_url) },
    // The API dials the endpoint but keeps the URL's host for TLS, so no private DNS is needed.
    { name = "DECODER_RING_ARS_DIAL_ADDR", value = "${local.decoder_ring_ars_dial_host}:443" },
    { name = "DECODER_RING_IAM_AUTH", value = "true" },
    { name = "DECODER_RING_NIST_ENABLED", value = tostring(var.decoder_ring_nist_enabled) },
  ] : []
}

resource "aws_security_group" "decoder_ring_endpoint" {
  count       = var.decoder_ring_enabled ? 1 : 0
  name        = "ztmf-decoder-ring-endpoint${local.name_suffix}"
  description = "Decoder Ring PrivateLink endpoint - HTTPS from the API task"
  vpc_id      = data.aws_vpc.ztmf.id

  ingress {
    description     = "HTTPS from the API task"
    from_port       = 443
    to_port         = 443
    protocol        = "tcp"
    security_groups = [aws_security_group.ztmf_api_task.id]
  }
}

resource "aws_vpc_endpoint" "decoder_ring_ars" {
  count               = var.decoder_ring_enabled ? 1 : 0
  vpc_id              = data.aws_vpc.ztmf.id
  service_name        = data.aws_vpc_endpoint_service.decoder_ring_ars[0].service_name
  vpc_endpoint_type   = "Interface"
  subnet_ids          = local.decoder_ring_endpoint_subnet_ids
  security_group_ids  = [aws_security_group.decoder_ring_endpoint[0].id]
  private_dns_enabled = false

  tags = {
    Name = "ztmf-decoder-ring-ars${local.name_suffix}"
  }

  lifecycle {
    precondition {
      condition     = length(local.decoder_ring_endpoint_subnet_ids) > 0
      error_message = "None of ZTMF's private subnets is in a zone Decoder Ring's endpoint service offers."
    }
  }
}
