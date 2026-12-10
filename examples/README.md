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
