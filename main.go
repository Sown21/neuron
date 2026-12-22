package main

import (
	"html/template"
	"log"
	"net/http"
)

type IndexData struct {
	Title string
}

func main() {
	http.HandleFunc("GET /{$}", getIndex)
	log.Println("neuron écoute sur :8080")
	err := http.ListenAndServe(":8080", nil)
	if err != nil {
		log.Fatalf("démarrage du serveur : %v", err)
	}
}

func getIndex(w http.ResponseWriter, r *http.Request) {
	data := IndexData{Title: "Neuron"}
	tmpl, err := template.ParseFiles("./templates/index.html")
	if err != nil {
		http.Error(w, "Erreur interne du server", http.StatusInternalServerError)
		log.Printf("chargement du template index.html : %v", err)
		return
	}
	err = tmpl.Execute(w, data)
	if err != nil {
		http.Error(w, "Erreur interne du server", http.StatusInternalServerError)
		log.Printf("rendu du template index.html : %v", err)
		return
	}
}
