module github.com/CyrilGendarme/go-shop

go 1.21

require github.com/CyrilGendarme/go-payments v0.0.0

require gopkg.in/yaml.v3 v3.0.1

// go-payments is a git submodule (git clone --recurse-submodules).
replace github.com/CyrilGendarme/go-payments => ./go-payments
