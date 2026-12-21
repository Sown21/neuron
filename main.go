package main

import (
	"log"
	"net/http"
)

func main() {
	log.Println("neuron écoute sur :8080")
	err := http.ListenAndServe(":8080", nil)
	if err != nil {
		log.Fatalf("démarrage du serveur : %v", err)
	}
}
