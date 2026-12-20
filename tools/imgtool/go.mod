module github.com/unikraft-cloud/x/tools/imgtool

go 1.27.5

replace (
	unikraft.com/x/compress => ../../compress
	unikraft.com/x/image-spec => ../../image-spec
	unikraft.com/x/mergefs => ../../mergefs
)

require (
	github.com/alecthomas/kong v1.17.0
	github.com/charmbracelet/colorprofile v0.4.3
	github.com/containerd/containerd/v2 v2.4.3
	github.com/containerd/platforms v1.0.0-rc.5
	github.com/distribution/reference v0.6.0
	github.com/docker/cli v29.10.2+incompatible
	github.com/opencontainers/image-spec v1.1.1
	github.com/stretchr/testify v1.12.1
	github.com/tonistiigi/units v0.0.0-20180711220420-6950e57a87ea
	github.com/unikraft/go-archivefs v0.0.0-20261124155100-7c53c03d86ce
	unikraft.com/x/image-spec v0.0.0-20261214091856-0e2c8f36abea
	unikraft.com/x/io v0.0.0-20261214091856-0e2c8f36abea
	unikraft.com/x/kingkong v0.0.0-20261215103614-744480d80493
	unikraft.com/x/log v0.0.0-20261214091856-0e2c8f36abea
	unikraft.com/x/mergefs v0.0.0-20261214091856-0e2c8f36abea
	unikraft.com/x/version v0.0.0-20261214091856-0e2c8f36abea
)

require (
	charm.land/lipgloss/v2 v2.1.2-0.20261126165533-22b09d7f3566 // indirect
	github.com/MakeNowJust/heredoc v1.0.0 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/charmbracelet/ultraviolet v0.0.0-20260812204455-68fa937c71be // indirect
	github.com/charmbracelet/x/ansi v0.12.1 // indirect
	github.com/charmbracelet/x/term v0.2.2 // indirect
	github.com/charmbracelet/x/termios v0.1.1 // indirect
	github.com/charmbracelet/x/windows v0.2.2 // indirect
	github.com/clipperhouse/displaywidth v0.11.0 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/containerd/errdefs v1.0.0 // indirect
	github.com/containerd/log v0.2.0 // indirect
	github.com/containerd/log/otel v0.1.0 // indirect
	github.com/containerd/ttrpc v1.2.10 // indirect
	github.com/containerd/typeurl/v2 v2.3.0 // indirect
	github.com/docker/docker-credential-helpers v0.9.9 // indirect
	github.com/felixge/httpsnoop v1.1.0 // indirect
	github.com/go-logr/logr v1.4.4 // indirect
	github.com/go-logr/stdr v1.2.2 // indirect
	github.com/gofrs/flock v0.13.2 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/klauspost/compress v1.21.0 // indirect
	github.com/lucasb-eyer/go-colorful v1.4.1 // indirect
	github.com/mattn/go-colorable v0.1.16 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/mattn/go-runewidth v0.0.31 // indirect
	github.com/moby/locker v1.0.1 // indirect
	github.com/muesli/cancelreader v0.2.2 // indirect
	github.com/opencontainers/go-digest v1.0.0 // indirect
	github.com/rivo/uniseg v0.4.7 // indirect
	github.com/rs/zerolog v1.35.1 // indirect
	github.com/sirupsen/logrus v1.10.2 // indirect
	github.com/xo/terminfo v1.0.0 // indirect
	go.opentelemetry.io/auto/sdk v1.2.2 // indirect
	go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp v0.72.0 // indirect
	go.opentelemetry.io/otel v1.48.0 // indirect
	go.opentelemetry.io/otel/log v1.48.0 // indirect
	go.opentelemetry.io/otel/metric v1.48.0 // indirect
	go.opentelemetry.io/otel/trace v1.48.0 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20261202194610-22e8acf14972 // indirect
	google.golang.org/grpc v1.86.0 // indirect
	google.golang.org/protobuf v1.36.12 // indirect
	unikraft.com/x/colors v0.0.0-20261214091856-0e2c8f36abea // indirect
	unikraft.com/x/compress v0.0.0-20261214091856-0e2c8f36abea // indirect
	unikraft.com/x/guesstermwidth v0.0.0-20261214091856-0e2c8f36abea // indirect
)
