package main

import (
	"net/http"
	"log"
)

func main() {
	err := http.ListenAndServe(":8080", nil)
	if err != nil {
    	log.Fatalf("démarrage du serveur : %v", err)
	}
}