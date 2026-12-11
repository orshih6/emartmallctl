# emartmallctl as an MCP server over streamable HTTP.
#   docker run -e EMARTMALLCTL_MCP_TOKEN=... -p 8811:8811 ghcr.io/orshih6/emartmallctl
# The session (token only) lives in /home/nonroot/.config/emartmallctl/session.json:
# mount a volume there to keep a sign-in. Signed out, only the public tools work.
FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X github.com/orshih6/emartmallctl/internal/cli.version=${VERSION}" \
    -o /out/emartmallctl ./cmd/emartmallctl

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/emartmallctl /emartmallctl
ENV HOME=/home/nonroot
USER nonroot:nonroot
EXPOSE 8811
ENTRYPOINT ["/emartmallctl"]
CMD ["mcp", "--http", ":8811"]
