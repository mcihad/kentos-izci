module github.com/mcihad/kentos-izci/sdk/go/izcipgx

go 1.26.0

require (
	github.com/jackc/pgx/v5 v5.13.0
	github.com/mcihad/kentos-izci/sdk/go v0.0.0-20261215061350-b94fea37b316
)

require (
	connectrpc.com/connect v1.21.1 // indirect
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/puddle/v2 v2.2.4 // indirect
	github.com/stretchr/testify v1.12.1 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/text v0.45.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20261221170044-6871568f69e5 // indirect
	google.golang.org/protobuf v1.36.12 // indirect
)

// Only this repository builds with the replacement; applications resolve the
// version above, so it must name a pushed commit.
replace github.com/mcihad/kentos-izci/sdk/go => ../
