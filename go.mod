module github.com/darkraken007/daytrack

go 1.24

require (
	github.com/golang-jwt/jwt/v5 v5.2.1
	github.com/jackc/pgx/v5 v5.7.2
	golang.org/x/crypto v0.31.0
)

require (
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/puddle/v2 v2.2.2 // indirect
	golang.org/x/sync v0.10.0 // indirect
	golang.org/x/text v0.21.0 // indirect
)

// golang.org/x/* is served from a Google vanity domain that some build networks
// cannot reach. These point at the official Go team GitHub mirrors - identical
// code, reachable anywhere. Drop this block and re-run `go mod tidy` if your
// build host can reach proxy.golang.org.
replace (
	golang.org/x/crypto => github.com/golang/crypto v0.31.0
	golang.org/x/sync => github.com/golang/sync v0.10.0
	golang.org/x/text => github.com/golang/text v0.21.0
)
