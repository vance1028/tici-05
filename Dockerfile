# syntax=docker/dockerfile:1

# --- build stage ---
FROM golang:1.26 AS build
ENV GOTOOLCHAIN=local \
    CGO_ENABLED=0 \
    TZ=UTC
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
RUN go build -trimpath -ldflags="-s -w" -o /out/tici ./cmd/tici

# --- verify stage: the same checks the project runs on a workstation ---
# It is deliberately off the default build path: BuildKit skips stages nothing depends on,
# so `docker build .` builds the runtime image without running any of this. Use
# `docker build --target verify .` to run the gate.
FROM build AS verify
RUN test -z "$(gofmt -l .)"
RUN go vet ./...
RUN go test ./... -count=1

# --- runtime stage ---
FROM scratch AS runtime
COPY --from=build /out/tici /tici
ENV PORT=56421
EXPOSE 56421
USER 65532:65532
ENTRYPOINT ["/tici"]
