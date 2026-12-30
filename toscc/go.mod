module toscc

go 1.25.0

require (
	goc32 v0.0.0
	tosfmt v0.0.0
)

require (
	goc/common v0.0.0 // indirect
	goc/frontend v0.0.0 // indirect
)

replace (
	goc/common => ../goc32/internal/common
	goc/frontend => ../goc32/internal/frontend
	goc32 => ../goc32
	tosfmt => ../shared/tosfmt
)
