package main

import (
	"log"
	"net/http"
	"os"

	"github.com/gorilla/mux"
)

// newRouter создаёт маршрутизатор приложения без зарегистрированных маршрутов.
func newRouter() *mux.Router {
	return mux.NewRouter()
}

// httpAddress возвращает настроенный адрес сервера или адрес по умолчанию.
func httpAddress() string {
	if addr := os.Getenv("HTTP_ADDR"); addr != "" {
		return addr
	}
	return ":8080"
}

// main запускает HTTP-сервер и сообщает о невозможности запуска.
func main() {
	log.Fatal(http.ListenAndServe(httpAddress(), newRouter()))
}
