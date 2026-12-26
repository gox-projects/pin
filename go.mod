module github.com/gox-projects/pin

go 1.27

toolchain go1.27.2

replace github.com/robertpanvip/gox-core => ../gox-core

replace github.com/gox-projects/gox-backend/rust/go => ../gox-backend/rust/go

require (
	github.com/gox-projects/gox-backend/rust/go v0.0.0-00010101000000-000000000000
	github.com/robertpanvip/gox-core v0.6.17
)

require (
	github.com/makiuchi-d/gozxing v0.1.1 // indirect
	github.com/rivo/uniseg v0.4.7 // indirect
	golang.org/x/text v0.3.7 // indirect
	golang.org/x/xerrors v0.0.0-20200804184101-5ec99f83aff1 // indirect
)
