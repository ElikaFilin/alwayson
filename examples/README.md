# Lab examples

`alwayson-lab-demo-services.json` is a synthetic, credential-free x-ray
service map for the disposable Lab 2 Kind cluster:

```text
web → ateapi → postgres
             ↘ redis
atecontroller-image-pull-demo → ateapi
```

The `atecontroller-image-pull-demo` entry lets Alwayson resolve the temporary
`ImagePullBackOff` exercise to a service and open an issue instead of dropping
the event as unmapped noise.

Build the x-ray snapshot with local Ollama embeddings:

```bash
xray graph servicemap \
  -in examples/alwayson-lab-demo-services.json \
  -label alwayson-lab-demo-services \
  -snapshot-dir ~/.xray-maps \
  -embedding-endpoint http://127.0.0.1:11434 \
  -embedding-model nomic-embed-text \
  -embedding-dims 256 \
  -summary 'alwayson-lab-demo-services: Lab 2 demonstration service topology.'
```

Start or restart x-ray with `graph serve-snapshots`, then run Alwayson with
`--xray-map=alwayson-lab-demo-services`.

## Optional: scoped chat remediation for the image-pull exercise

`k8s/alwayson-chat-remediator.yaml` creates a separate identity for this
disposable lab. It can read the same diagnostic resources as the existing
read-only identity, but can patch only the
`alwayson-lab/atecontroller-image-pull-demo` Deployment. It cannot create or
delete resources, run commands in Pods, access Secrets or ConfigMaps, or
modify another namespace or Deployment.

Apply it only to the local Lab 2 cluster:

```bash
kubectl --context kind-alwayson-lab apply \
  -f examples/k8s/alwayson-chat-remediator.yaml
```

Create a 24-hour token and a kubeconfig containing only that identity. Keep
both outside the repository. This helper uses your local Kind administrator
kubeconfig only to mint the ServiceAccount token and copy the cluster endpoint
and CA; it does not copy administrator credentials:

```bash
bash examples/k8s/create-chat-remediator-kubeconfig.sh \
  ~/.kube/config \
  ~/.kube/alwayson-lab-chat-remediator.kubeconfig
```

Run it again after the 24-hour token expires. Copy
`k8s/k8s-chat-remediator.toml` outside the repository, set its `kubeconfig`
path, and set `read_only = false` as shown. The helper deliberately names the
repair kubeconfig context `alwayson-lab-readonly`: that is the context label
pinned by this lab's Alwayson process, not the identity name. It replaces the
previous destination kubeconfig when renewing the token.

The MCP configuration itself and Alwayson should both expose only diagnostic
tools plus the one generic apply tool required for this exercise:

```bash
--mcp-allow-tools=k8s=api_resources_list,events_list,pods_get,pods_list,pods_list_in_namespace,pods_log,resources_get,resources_list,resources_create_or_update
```

`resources_create_or_update` uses Server-Side Apply. Kubernetes RBAC can
restrict it to one object but cannot restrict it to just the image field.
The chat prompt therefore requires a fresh user request before a write,
reading the current Deployment first, preserving its other fields, and
verifying the result afterward. Do not use this identity for production.
