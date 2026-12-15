// Command arknas-web shows the server's pages. See internal/web.
package main

import (
	"context"
	"log"
	"net"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"arrayinspect/internal/manage"
	"arrayinspect/internal/web"
	"arrayinspect/web/ui"
)

func main() {
	log.SetFlags(0)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	s := &web.Server{Manager: manage.Socket, Files: ui.Files()}
	p, err := s.Ports(ctx)
	for i := 0; err != nil && i < 20 && ctx.Err() == nil; i++ { // it's started at the same time
		time.Sleep(500 * time.Millisecond)
		p, err = s.Ports(ctx)
	}
	if err != nil {
		log.Print("the management service doesn't answer, so the usual ports are used: ", err)
		p = manage.Ports{HTTPS: 443, HTTP: 80} // without https://, as a new server
	}
	if !p.Secure && p.HTTP != 0 {
		// Without https://. If the port can't be used, 80 is better than nothing.
		s.Plain = true
		plain, err := net.Listen("tcp", ":"+strconv.Itoa(p.HTTP))
		if err != nil && p.HTTP != 80 {
			log.Printf("port %d can't be used, so it's 80 for now: %v", p.HTTP, err)
			plain, err = net.Listen("tcp", ":80")
		}
		if err != nil {
			log.Fatal(err)
		}
		go s.WatchHome(ctx)
		go s.WatchNames(ctx)
		if err := s.Serve(ctx, nil, plain); err != nil {
			log.Fatal(err)
		}
		return
	}
	safe, err := net.Listen("tcp", ":"+strconv.Itoa(p.HTTPS))
	if err != nil && p.HTTPS != 443 { // better there than nowhere
		log.Printf("port %d can't be used, so it's 443 for now: %v", p.HTTPS, err)
		p = manage.Ports{HTTPS: 443}
		safe, err = net.Listen("tcp", ":443")
	}
	if err != nil {
		log.Fatal(err)
	}
	s.Port = strconv.Itoa(p.HTTPS)
	var plain net.Listener
	if p.HTTP != 0 {
		if plain, err = net.Listen("tcp", ":"+strconv.Itoa(p.HTTP)); err != nil {
			log.Print("pages can't be reached without https://: ", err)
			plain = nil
		}
	}
	go s.WatchHome(ctx)
	go s.WatchNames(ctx)
	if err := s.Serve(ctx, safe, plain); err != nil {
		log.Fatal(err)
	}
}
