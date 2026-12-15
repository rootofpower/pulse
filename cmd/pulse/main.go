// Command pulse is a lightweight uptime and TLS certificate monitor
// that exposes its results as Prometheus metrics.
//
// Every Go program starts in package "main" with a func main().
// Code under cmd/<name>/ is the convention for buildable binaries.
package main

import "fmt"

func main() {
	fmt.Println("pulse: uptime & TLS monitor (work in progress)")
}
