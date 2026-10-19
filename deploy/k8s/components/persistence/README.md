# Persistence component (optional)

Enable durable Llull indices by adding this component to an overlay:

```yaml
components:
  - ../components/persistence
```

It creates a `llull-data` PVC (1Gi, `local-path`) and mounts it at `/data`,
which is the default `DB_PATH` used by the Llull server for BoltDB.

Remove the component to deploy Llull with ephemeral storage. Existing indices
are not migrated automatically; run the consumer's reindex action (for example
`buyer.reindex`) after enabling or recreating the PVC.
