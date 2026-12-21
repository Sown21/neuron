package main

import (
	"fmt"
	"log"
	"net/http"
)

func main() {
	http.HandleFunc("/", sayHello)
	log.Println("neuron écoute sur :8080")
	err := http.ListenAndServe(":8080", nil)
	if err != nil {
		log.Fatalf("démarrage du serveur : %v", err)
	}
}

func sayHello(w http.ResponseWriter, r *http.Request) {
	fmt.Fprintln(w, "Hello")
}
