"""Prints the controls of a few ZTMM functions from a ztmm-mappings fixture, URL-encoded
for decoder ring's export `pick` parameter (`make decoder-ring-fixtures`)."""
import json
import sys
import urllib.parse

FUNCTIONS = (
    "identity.access-management",
    "data.data-encryption",
    "devices.policy-enforcement-and-compliance-monitoring",
)

functions = json.load(open(sys.argv[1]))["functions"]
picks = sorted({c["controlNumber"] for f in FUNCTIONS for c in functions.get(f, [])})
print(urllib.parse.quote(",".join(picks)))
