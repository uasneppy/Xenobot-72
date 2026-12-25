---
title: Performance Profiling
description: Debug performance issues using Go pprof.
---

# Performance Profiling

Xenobot-72 supports Go's pprof profiling tool for diagnosing performance bottlenecks. This guide covers how to enable and use profiling endpoints.

:::danger[Production Safety]
pprof endpoints should **NEVER** be enabled in production. They expose detailed runtime information including memory contents, goroutine stacks, and internal state that can aid attackers. Only enable for development or debugging temporary issues in staging environments behind a firewall.
:::

## Enabling Profiling

### Environment Variable

```bash
# Enable pprof endpoints (development only!)
ENABLE_PPROF=true
# Required: without a token the endpoints are not served
METRICS_AUTH_TOKEN=<output of: openssl rand -hex 32>
```

Every request needs `Authorization: Bearer <token>`. `go tool pprof` cannot send that header, so download a profile with `curl` and open the file.

When enabled, the following endpoints become available:

| Endpoint | Description |
|----------|-------------|
| `/debug/pprof/` | Index of available profiles |
| `/debug/pprof/heap` | Heap memory profile |
| `/debug/pprof/goroutine` | Goroutine stack trace |
| `/debug/pprof/threadcreate` | Thread creation profile |
| `/debug/pprof/block` | Block (goroutine blocking) profile |
| `/debug/pprof/mutex` | Mutex contention profile |

:::note
The block and mutex profiles are **disabled by default** in Go. With `ENABLE_PPROF=true` set, the endpoints are exposed but will return empty data unless you enable collection via `GODEBUG=blockprofilerate=1,mutexprofilefraction=1` environment variable or `runtime.SetBlockProfileRate()` in code.
:::

### CPU Profiling

CPU profiling requires a separate request:

```bash
# Collect a CPU profile (the server has a 10s write timeout, so stay under it)
curl -H "Authorization: Bearer $METRICS_AUTH_TOKEN" -o cpu.pprof "http://localhost:8080/debug/pprof/profile?seconds=8"
```

## Using pprof

### Interactive Analysis

```bash
curl -H "Authorization: Bearer $METRICS_AUTH_TOKEN" -o heap.pprof http://localhost:8080/debug/pprof/heap
go tool pprof heap.pprof
```

Common commands in pprof:

| Command | Description |
|---------|-------------|
| `top` | Show top functions by resource usage |
| `web` | Open visual graph in browser |
| `list funcname` | Show source for specific function |
| `traces` | Print all sample traces |

### Examples

#### Web UI Mode

```bash
# Open web UI at http://localhost:8081
go tool pprof -http=:8081 heap.pprof
```

#### Goroutine Analysis

```bash
curl -H "Authorization: Bearer $METRICS_AUTH_TOKEN" -o goroutine.pprof http://localhost:8080/debug/pprof/goroutine
go tool pprof goroutine.pprof
```

## Flame Graphs

Flame graphs provide a visual representation of CPU or memory usage.

### Option 1: go tool pprof (Recommended)

```bash
go tool pprof -svg -output=heap-flamegraph.svg heap.pprof
go tool pprof -svg -output=cpu-flamegraph.svg cpu.pprof
```

### Option 2: FlameGraph Perl Scripts

For more control, use Brendan Gregg's FlameGraph tools:

```bash
# Clone the FlameGraph repository
git clone https://github.com/brendangregg/FlameGraph.git
cd FlameGraph

# Generate heap flame graph from pprof
# First, get the profile as raw protobuf
curl -s -H "Authorization: Bearer $METRICS_AUTH_TOKEN" http://localhost:8080/debug/pprof/heap > heap.pb

# Convert to SVG using go tool pprof to export folded stacks
go tool pprof -proto -output=heap.folded ./your-binary heap.pb

# Generate flame graph
./flamegraph.pl heap.folded > heap-flamegraph.svg
```

## Common Performance Issues

### High Memory Usage

1. Collect heap profile during peak usage
2. Look for objects that shouldn't be retained
3. Check for unbounded caches or slices

### Goroutine Leaks

1. Compare goroutine profiles over time
2. Look for goroutines waiting on channels
3. Check for missing context cancellations

### CPU Spikes

1. Collect CPU profile during spike
2. Identify hot code paths
3. Look for busy loops or excessive locking

## Production Alternatives

:::tip
For production environments, use Prometheus metrics and the built-in auto-remediation system instead of pprof. They provide observability without exposing internal runtime details.
:::

For production monitoring without pprof:

- Use Prometheus metrics for observability
- Enable `ENABLE_PERFORMANCE_MONITORING` for auto-remediation
- Monitor `/metrics` endpoint for custom metrics
- Use external APM tools (Datadog, New Relic)

## Troubleshooting

### Profile is Empty

- Ensure traffic is hitting the bot during collection
- CPU profiles require active processing

### Connection Refused

- Verify `ENABLE_PPROF=true` is set
- Check bot is running and port is correct
- Ensure firewall allows access to pprof port
