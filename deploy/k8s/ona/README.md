# ONA platform overlay (`platform-llull`)

Deployment for the `gaudi-platform` cluster, namespace `gaudi-platform`.

- Image: `155.133.27.1:5000/llull:v0.1.2`.
- Service: `platform-llull:8080`.
- Secrets: `AUTH_TOKEN` from `gaudi-secrets/LLULL_TOKEN` (optional).
- **Persistence enabled** via `components/persistence` (PVC `llull-data` at
  `/data`).

Apply:

```bash
kubectl apply -k deploy/k8s/ona
```

To deploy with ephemeral storage, remove the `components` entry from
`kustomization.yaml` and re-apply.

After enabling persistence for an existing deployment, reindex consumers
(for example `buyer.reindex` in `realestate.buyer`).
