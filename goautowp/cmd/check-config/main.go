// Command check-config validates a rendered Go configuration from stdin.
package main

import (
	"log"
	"os"

	"github.com/autowp/goautowp/internal/config"
)

func main() {
	_, err := config.ReadConfig(".", os.Stdin)
	if err != nil {
		log.Fatal(err)
	}
}
