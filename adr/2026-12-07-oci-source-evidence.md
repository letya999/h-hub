# Verify source declarations for OCI images

Accepted (owner decision D1, 2026-12-07). When the catalogs have no matching entry, accept an OCI digest if its `source` and `revision` labels identify a public GitHub repository and a verified commit of that repository. Read declarations at that commit and use the pinned image configuration for launch. Label model-supplied facts as proposed and require review of the resulting recipe.
