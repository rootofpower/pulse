# pulse

[![CI](https://github.com/rootofpower/pulse/actions/workflows/ci.yml/badge.svg)](https://github.com/rootofpower/pulse/actions/workflows/ci.yml)
![Go](https://img.shields.io/github/go-mod/go-version/rootofpower/pulse)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

**pulse** is a small uptime and TLS certificate monitor written in Go. It probes HTTP(S) endpoints
on a schedule and exposes the results as **Prometheus metrics**, ready for dashboards and alerting.

![Grafana dashboard provisioned by the demo stack](docs/grafana.png)

<sub>The Grafana dashboard from the [demo stack](#full-demo-stack-docker-compose). Two targets in the example config
(`expired-cert` and `nothing-listening`) are broken on purpose to show failure detection.</sub>

- Concurrent probing: one goroutine per target, each with its own interval and timeout
- Checks HTTP status, response time and **TLS certificate expiry**
- Prometheus `/metrics` endpoint and a `/healthz` endpoint
- Declarative YAML config with strict validation
- Graceful shutdown on `SIGINT`/`SIGTERM`, structured JSON logs (`log/slog`)
- 21 MB distroless, non-root Docker image
- One-command demo stack: **Prometheus + Grafana** with a provisioned dashboard and alert rules
- Hardened **Kubernetes** manifests (kustomize)
- CI: tests with race detector, golangci-lint, **unit-tested alert rules** (promtool), manifest validation, Docker build

## Architecture

```mermaid
flowchart LR
    cfg[config.yaml] --> main

    subgraph pulse
        main --> run[probe.Run]
        run -->|goroutine| c1[Check: target A]
        run -->|goroutine| c2[Check: target B]
        c1 --> rec[metrics.Record]
        c2 --> rec
        rec --> ep["GET /metrics"]
    end

    c1 -->|HTTP / TLS| A[(target A)]
    c2 -->|HTTP / TLS| B[(target B)]

    prom[Prometheus] -->|scrape| ep
    prom --> rules[alert rules]
    graf[Grafana] -->|query| prom
```

## Quick start

### Full demo stack (Docker Compose)

```sh
docker compose up -d --build
```

| Service    | URL                                                            |
| ---------- | -------------------------------------------------------------- |
| pulse      | http://localhost:8080/metrics                                  |
| Prometheus | http://localhost:9090 (see `/alerts`)                          |
| Grafana    | http://localhost:3000 (anonymous viewer, `admin`/`admin` to edit) |

The example config includes two broken targets (an expired certificate and a closed port),
so you can watch `TargetDown` alerts fire within about a minute.

### Run locally

Requires Go 1.27+.

```sh
make run          # builds bin/pulse and runs it with config.example.yaml
curl -s localhost:8080/metrics | grep ^pulse_
```

### Docker

```sh
docker build -t pulse .
docker run --rm -p 8080:8080 -v "$PWD/config.example.yaml:/etc/pulse/config.yaml:ro" pulse
```

## Configuration

```yaml
defaults:
  interval: 30s # how often each target is probed
  timeout: 5s   # per-request timeout, must not exceed interval

targets:
  - name: github
    url: https://github.com

  - name: api-health
    url: https://api.example.com/health
    interval: 10s
    timeout: 2s
    expected_status: 204
```

| Field             | Default | Description                                   |
| ----------------- | ------- | --------------------------------------------- |
| `name`            | —       | Unique target name, used as the metric label  |
| `url`             | —       | Absolute `http://` or `https://` URL          |
| `interval`        | `30s`   | Time between probes (minimum `1s`)            |
| `timeout`         | `5s`    | Request timeout (must not exceed `interval`)  |
| `expected_status` | `200`   | HTTP status that counts as success            |

Unknown keys are rejected, and every validation error is reported at once.

Command-line flags:

| Flag          | Default       | Description                      |
| ------------- | ------------- | -------------------------------- |
| `-config`     | `config.yaml` | Path to the config file          |
| `-listen`     | `:8080`       | Address of the HTTP server       |
| `-log-format` | `text`        | `text` or `json`                 |
| `-version`    |               | Print version and exit           |

## Metrics

| Metric                                     | Type      | Labels             | Description                                      |
| ------------------------------------------ | --------- | ------------------ | ------------------------------------------------ |
| `pulse_probe_up`                           | gauge     | `target`           | `1` if the last probe succeeded, else `0`        |
| `pulse_probe_duration_seconds`             | histogram | `target`           | Time until response headers were received        |
| `pulse_http_status_code`                   | gauge     | `target`           | Last HTTP status code (`0` = no response)        |
| `pulse_ssl_cert_expiry_timestamp_seconds`  | gauge     | `target`           | Unix time when the leaf certificate expires      |
| `pulse_probes_total`                       | counter   | `target`, `result` | Probes by result (`success` / `failure`)         |
| `pulse_build_info`                         | gauge     | `version`, `goversion` | Always `1`; carries build metadata           |

Go runtime and process metrics (`go_*`, `process_*`) are exported too.

Handy queries:

```promql
# Days until each certificate expires
(pulse_ssl_cert_expiry_timestamp_seconds - time()) / 86400

# p95 latency per target
histogram_quantile(0.95, sum by (target, le) (rate(pulse_probe_duration_seconds_bucket[5m])))

# Availability over the last 24h
avg_over_time(pulse_probe_up[24h]) * 100
```

## Alerts

Defined in [`deploy/prometheus/alerts.yml`](deploy/prometheus/alerts.yml) and unit-tested in
[`alerts_test.yml`](deploy/prometheus/alerts_test.yml) with `promtool test rules`.

| Alert                  | Condition                               | Severity |
| ---------------------- | --------------------------------------- | -------- |
| `PulseExporterDown`    | Prometheus cannot scrape pulse for 1m   | critical |
| `TargetDown`           | Probe failing for 1m                    | critical |
| `TargetSlow`           | p95 latency > 1s for 5m                 | warning  |
| `CertExpiringSoon`     | Certificate expires in < 14 days        | warning  |
| `CertExpiringCritical` | Certificate expires in < 3 days         | critical |

## Kubernetes

```sh
kubectl apply -k deploy/k8s
kubectl -n monitoring port-forward svc/pulse 8080:8080
```

The manifests run pulse as non-root with a read-only root filesystem and all capabilities dropped.
The ConfigMap is generated from [`deploy/k8s/pulse-config.yaml`](deploy/k8s/pulse-config.yaml) with a
content hash, so editing the config rolls the Deployment automatically.

Testing locally with [kind](https://kind.sigs.k8s.io/):

```sh
kind create cluster --name pulse
docker build -t pulse:local . && kind load docker-image pulse:local --name pulse
kubectl kustomize deploy/k8s | sed 's|ghcr.io/rootofpower/pulse:latest|pulse:local|' | kubectl apply -f -
```

## Development

```sh
make help      # list all targets
make test      # unit tests with the race detector
make lint      # golangci-lint (Docker)
make check     # everything CI runs: vet, tests, lint, alert tests, manifest validation
```

Unit tests need no network access: probes run against local `httptest` servers,
including a TLS server to check certificate expiry handling.

```
cmd/pulse/          entrypoint: flags, HTTP server, graceful shutdown
internal/config/    YAML loading, defaults and validation
internal/probe/     single HTTP check + concurrent scheduler
internal/metrics/   Prometheus collectors
deploy/             Prometheus, Grafana and Kubernetes configuration
```

## License

[MIT](LICENSE)
