# tree-sitter needs cgo, so the build image has a C toolchain.
FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api \
 && CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o /out/worker ./cmd/worker

# The C# analyzer (Roslyn): parses and binds source, never builds or runs it.
FROM mcr.microsoft.com/dotnet/sdk:11.0 AS csindex
WORKDIR /src
COPY tools/csindex ./
RUN DOTNET_CLI_TELEMETRY_OPTOUT=1 dotnet publish -c Release -o /out/csindex --nologo

# The TypeScript analyzer: the compiler reads source, never builds or runs it.
FROM node:24-bookworm-slim AS tsindex
WORKDIR /src
COPY tools/tsindex/package.json tools/tsindex/package-lock.json ./
RUN npm ci --omit=dev --no-audit --no-fund --ignore-scripts
COPY tools/tsindex/index.mjs ./

# .NET runtime + ASP.NET Core shared framework: what csindex runs on and the
# reference assemblies it binds the analyzed code against.
FROM mcr.microsoft.com/dotnet/aspnet:11.0 AS dotnet

FROM debian:bookworm-slim AS runtime
# git: shallow clones and git log. Nothing from analyzed repos is executed.
# chromium + fonts: the PDF report (headless, offline; see docs/DECISIONS.md).
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates curl \
    chromium fonts-inter fonts-dejavu-core \
 && rm -rf /var/lib/apt/lists/* && useradd -m -u 10001 repoatlas
# Chrome's sandbox needs user namespaces that Docker's default seccomp
# profile blocks for a non-root user: the report renderer adds --no-sandbox
# (the page is our own HTML, rendered offline with every request blocked).
ENV CHROME_PATH=/usr/bin/chromium CHROME_NO_SANDBOX=true
WORKDIR /app
COPY --from=build /out/api /usr/local/bin/api
COPY --from=build /out/worker /usr/local/bin/worker
COPY --from=dotnet /usr/share/dotnet /usr/share/dotnet
COPY --from=csindex /out/csindex /usr/local/lib/repoatlas/csindex
COPY --from=tsindex /usr/local/bin/node /usr/local/bin/node
COPY --from=tsindex /src /usr/local/lib/repoatlas/tsindex
ENV TSINDEX_BIN=/usr/local/lib/repoatlas/tsindex/index.mjs TSINDEX_NODE=/usr/local/bin/node
ENV DOTNET_ROOT=/usr/share/dotnet CSINDEX_BIN=/usr/local/lib/repoatlas/csindex/repoatlas-csindex \
    DOTNET_CLI_TELEMETRY_OPTOUT=1 DOTNET_SYSTEM_GLOBALIZATION_INVARIANT=1
COPY testdata/repos ./testdata/repos
USER repoatlas
# Safe defaults for the image: no dev/demo login and APP_SECRET_KEY required
# (docker-compose.yml overrides APP_ENV=development for local use).
ENV APP_ENV=production
EXPOSE 8080
