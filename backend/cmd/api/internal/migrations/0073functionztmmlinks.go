package migrations

func init() {
	appendMigration(
		"link function lineages to the ZTMM functions decoder ring maps controls to",
		`
-- ztmf-misc#446. ZTMF stores only which CISA ZTMM function each of its functions
-- covers; decoder ring owns which controls map to that ZTMM function, and ZTMF
-- reads them from it at request time. The id is decoder ring's ZTMMGuidance.id,
-- which names the same function in its ARS and NIST catalogs, so this table does
-- not change when another catalog is added. NIST covers fewer functions (no
-- Governance, cross-cutting or Data Logging); a link to one of those simply
-- finds no controls there.
--
-- Keyed on root_functionid, not functionid: a link holds for the function in every
-- questionnaire version, and is not catalog content a draft has to fork (0071).
-- A function may cover more than one ZTMM function. A root row is deleted only
-- with a draft lineage, and its links go with it. The FK is on the primary key,
-- not 0071's (functionid, root_functionid) index, so 0071 still rolls back alone.
CREATE TABLE IF NOT EXISTS public.function_ztmm_links (
    root_functionid  INT  NOT NULL,
    ztmm_function_id TEXT NOT NULL,
    PRIMARY KEY (root_functionid, ztmm_function_id),
    CONSTRAINT function_ztmm_links_root_fkey
        FOREIGN KEY (root_functionid)
        REFERENCES public.functions (functionid) ON DELETE CASCADE
);

-- Seeded by function name, as 0056 orders questions: every edition of a function
-- shares the name, and each edition's lineage is linked. Names absent here (the
-- empire seed's) get no row and show no controls. Four ZTMF functions have no
-- ZTMM function of their own and take the one they assess (confirmed with the
-- ZTMF team): phishing-resistant MFA and developer authentication are
-- authentication of users; compliance monitoring of containers and VMs is
-- CISA's Policy Enforcement & Compliance Monitoring.
INSERT INTO public.function_ztmm_links (root_functionid, ztmm_function_id)
SELECT DISTINCT f.root_functionid, v.ztmm_function_id
FROM public.functions f
JOIN (VALUES
    ('AccessManagement',                    'identity.access-management'),
    ('Authentication-NPEs',                 'identity.authentication-npe'),
    ('Authentication-Users',                'identity.authentication-users'),
    ('Authentication-Developers',           'identity.authentication-users'),
    ('PhishingResistantMFA',                'identity.authentication-users'),
    ('IdentityStores-APIs',                 'identity.id-stores-api'),
    ('IdentityStores-Developers',           'identity.id-stores-developer'),
    ('IdentityStores-Users',                'identity.id-stores-user'),
    ('RiskAssessment',                      'identity.risk-assessments'),
    ('Identity-VisibilityAnalytics',        'identity.visibility-and-analytics-capability'),
    ('Identity-AutomationOrchestration',    'identity.automation-and-orchestration-capability'),
    ('Identity-Governance',                 'identity.governance-and-enforcement-capability'),
    ('PolicyEnforcement',                   'devices.policy-enforcement'),
    ('ComplianceMonitoring-Containers',     'devices.policy-enforcement'),
    ('ComplianceMonitoring-VMs',            'devices.policy-enforcement'),
    ('AssetRiskManagement',                 'devices.asset-and-supply-chain-risk-management'),
    ('ResourceAccess',                      'devices.resource-access'),
    ('Device-ThreatProtection',             'devices.device-threat-protection'),
    ('Device-VisibilityAnalytics',          'devices.visibility-and-analytics-capability'),
    ('Device-AutomationOrchestration',      'devices.automation-and-orchestration-capability'),
    ('Device-Governance',                   'devices.governance-and-enforcement-capability'),
    ('NetworkSegmentation',                 'networks.network-segmentation'),
    ('NetworkTrafficManagement',            'networks.network-traffic-management'),
    ('Network-Encryption',                  'networks.traffic-encryption'),
    ('NetworkResilience',                   'networks.network-resilience'),
    ('Network-VisibilityAnalytics',         'networks.visibility-and-analytics-capability'),
    ('Network-AutomationOrchestration',     'networks.automation-and-orchestration-capability'),
    ('Network-Governance',                  'networks.governance-and-enforcement-capability'),
    ('AccessAuthorization-API',             'applications.application-access-API'),
    ('AccessAuthorization-Users',           'applications.application-access-users'),
    ('Application-ThreatProtection',        'applications.application-threat-protection'),
    ('AccessibleApplications',              'applications.accessible-applications'),
    ('SecureDevDeployWorkflow',             'applications.secure-development-and-deployment-workflow'),
    ('Application-SecurityTesting',         'applications.application-security-testing'),
    ('Application-VisibilityAnalytics',     'applications.visibility-and-analytics-capability'),
    ('Application-AutomationOrchestration', 'applications.automation-and-orchestration-capability'),
    ('Application-Governance',              'applications.governance-and-enforcement-capability'),
    ('DataInventoryManagement',             'data.data-inventory-management'),
    ('DataCategorization',                  'data.data-categorization'),
    ('DataAvailability',                    'data.data-availability'),
    ('DataAccess',                          'data.data-access'),
    ('DataEncryption',                      'data.data-encryption'),
    ('Logging',                             'data.logging'),
    ('Data-VisibilityAnalytics',            'data.visibility-and-analytics-capability'),
    ('Data-AutomationOrchestration',        'data.automation-and-orchestration-capability'),
    ('Data-Governance',                     'data.governance-and-enforcement-capability'),
    ('Cross-VisibilityAnalytics',           'cross-cutting.visibility-and-analytics'),
    ('Cross-AutomationOrchestration',       'cross-cutting.automation-and-orchestration'),
    ('Cross-Governance',                    'cross-cutting.governance-and-enforcement')
) AS v(function, ztmm_function_id) ON v.function = f.function
ON CONFLICT DO NOTHING;
		`,
		`
DROP TABLE IF EXISTS public.function_ztmm_links;
		`)
}
