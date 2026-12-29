// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command alerts-lab is a receiver of the webhook to try alerts with: it
// writes what arrives, and whether its signature is right.
//
//	AZTARN_LAB_SECRET=… go run ./tools/alerts-lab [-listen 127.0.0.1:9099]
//
// Its tests send the alerts of a whole collector to a real Alertmanager and to
// real Zabbix servers, and import the dashboards into a real Grafana with
// Prometheus. They need Docker, take public images, and remove their
// containers:
//
//	go test -tags alertslab ./tools/alerts-lab
package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/peker-cloud/aztarn/internal/testkit/receivers"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:9099", "address to listen on")
	flag.Parse()
	hook := receivers.NewWebhook(os.Getenv("AZTARN_LAB_SECRET"), false)
	defer hook.Close()
	s := &http.Server{Addr: *listen, ReadTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hook.ServeHTTP(w, r)
		for _, m := range hook.Got() {
			fmt.Printf("%s signed=%t %s\n%s\n", time.Now().Format(time.TimeOnly), m.Signed, m.Header.Get("Aztarn-Notification-Id"), m.Body)
		}
	})}
	fmt.Println("listening on http://" + *listen)
	if err := s.ListenAndServe(); err != nil {
		fmt.Fprintln(os.Stderr, "alerts-lab:", err)
		os.Exit(1)
	}
}
