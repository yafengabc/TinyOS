module tinyos

go 1.25.0

require (
	golang.org/x/term v0.25.0
	tosfmt v0.0.0-00010101000000-000000000000
	tosxfer v0.0.0-00010101000000-000000000000
)

require (
	go.bug.st/serial v1.8.0 // indirect
	golang.org/x/sys v0.43.0 // indirect
)

replace (
	tosfmt => ./shared/tosfmt
	tosxfer => ./shared/tosxfer
)
