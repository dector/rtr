package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"time"
)

// @io
func main() {
	port := flag.Int("port", 8080, "loopback port to listen on")
	name := flag.String("name", "upstream", "name to include in responses")
	flag.Parse()

	server := &http.Server{
		Addr:              net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)),
		ReadHeaderTimeout: 5 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, "%s: %s %s\n", *name, r.Method, r.URL.RequestURI())
		}),
	}
	log.Fatal(server.ListenAndServe())
}
