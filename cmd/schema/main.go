package main

import (
	"fmt"
	"log"

	"github.com/highcard-dev/scroll"
)

func main() {
	b, err := scroll.New().Schema()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(b))
}
