# Resolve GitHub connector links to published images first

Accepted (owner decision D2, 2026-12-07). Try images declared by `server.json`, the repository's GHCR image, a Docker catalog image for the same repository, and the corresponding Docker Hub image. Require the image source to match and pin the reviewed recipe to the verified image revision. Keep the existing isolated root Python path when there is no eligible publication.
