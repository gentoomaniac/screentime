module github.com/gentoomaniac/screentime

go 1.27

require (
	connectrpc.com/connect v1.21.1
	github.com/alecthomas/kong v1.14.0
	github.com/rs/zerolog v1.34.0
	google.golang.org/protobuf v1.36.12
)

require (
	github.com/mattn/go-colorable v0.1.14 // indirect
	github.com/mattn/go-isatty v0.0.20 // indirect
	golang.org/x/sys v0.41.0 // indirect
)

tool (
	connectrpc.com/connect/cmd/protoc-gen-connect-go
	google.golang.org/protobuf/cmd/protoc-gen-go
)
