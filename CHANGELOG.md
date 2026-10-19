# Changelog

All notable changes to Llull Search Engine will be documented in this file.

## [0.1.2] - 2026-10-18

### Added
- Optional Kubernetes persistence component
  (`deploy/k8s/components/persistence`): creates a `llull-data` PVC and mounts
  it at `/data`, the default BoltDB path.
- ONA platform overlay (`deploy/k8s/ona`) with the persistence component
  enabled and the `platform-llull` deployment/service.

## [0.1.1] - 2026-10-18

### Fixed
- Search responses now include a `results` alias of `hits` with a top-level
  `title`, so SDK clients (`@gaudi/core` `LlullClient.search`) receive the
  expected payload while existing `hits` clients keep working.

## [Unreleased]

### Added
- **Multi-tenant index isolation**: Optional `LLULL_TENANT_PREFIX` env var or
  `X-Tenant` header to prefix all index names with a tenant identifier.
  Enables running multiple tenants on the same Llull instance without data
  collision (e.g. `makeyourcrew-space-abc123` instead of `space-abc123`).
