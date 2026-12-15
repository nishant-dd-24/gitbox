# Container runtime image

Gitbox's `--podman` and `--docker` backends run sessions in a container
image that you choose in `container.image`. The image must be pinned by
digest (`name@sha256:...`), and Gitbox never pulls it for you, so a
session never depends on what a tag points to on a given day.

## Build and pin

With Podman:

```sh
podman build -t localhost/gitbox-runtime -f contrib/container/Containerfile .
podman image inspect --format '{{.Digest}}' localhost/gitbox-runtime
```

Then set, in `~/.config/gitbox/config.json`:

```json
{ "backend": "podman", "container": { "image": "localhost/gitbox-runtime@sha256:<digest>" } }
```

With Docker, push the image to a registry you control (a locally built
image has no registry digest unless your Docker uses the containerd image
store) and use the digest `docker push` prints:

```json
{ "backend": "docker", "container": { "image": "registry.example.com/you/gitbox-runtime@sha256:<digest>" } }
```

`gitbox --check` then shows what the engine actually enforces.

## Requirements

- Rootless Podman, or Docker in rootless mode. A rootful engine is
  refused: access to it is equivalent to root on the computer.
- cgroup v2 with the memory, pids and cpu controllers delegated to your
  user, for the strict profile's limits.
- The image needs `bash` (or `sh`) and `git`. Toolchains can come from the
  image or from the host via `toolchain.extra_ro_paths`.
