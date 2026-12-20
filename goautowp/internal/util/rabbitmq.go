package util

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// WithQuit links legacy worker shutdown signals to cancellable operations.
func WithQuit(ctx context.Context, quit <-chan bool) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)

	go func() {
		select {
		case <-ctx.Done():
		case <-quit:
			cancel()
		}
	}()

	return ctx, cancel
}

func ConnectRabbitMQ(ctx context.Context, url string) (*amqp.Connection, error) {
	const retryDelay = 100 * time.Millisecond

	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	for {
		conn, err := DialRabbitMQ(ctx, url)
		if err == nil {
			return conn, nil
		}

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("wait for RabbitMQ: %w", errors.Join(ctx.Err(), err))
		case <-time.After(retryDelay):
		}
	}
}

// DialRabbitMQ interrupts both TCP connection setup and the TLS/AMQP handshake.
func DialRabbitMQ(ctx context.Context, url string) (*amqp.Connection, error) {
	uri, err := amqp.ParseURI(url)
	if err != nil {
		return nil, fmt.Errorf("parse RabbitMQ URI: %w", err)
	}

	const defaultTimeout = 30 * time.Second

	timeout := defaultTimeout
	if uri.ConnectionTimeout > 0 {
		timeout = time.Duration(uri.ConnectionTimeout) * time.Millisecond
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var stop func() bool

	conn, err := amqp.DialConfig(
		url,
		amqp.Config{Locale: "en_US", Dial: func(network, address string) (net.Conn, error) {
			raw, err := new(net.Dialer).DialContext(ctx, network, address)
			if err != nil {
				return nil, fmt.Errorf("dial RabbitMQ: %w", err)
			}

			stop = context.AfterFunc(ctx, func() { Close(raw) })

			return raw, nil
		}},
	)

	if stop != nil && !stop() {
		return nil, fmt.Errorf("RabbitMQ handshake: %w", ctx.Err())
	}

	if err != nil {
		return nil, fmt.Errorf("connect RabbitMQ: %w", err)
	}

	return conn, nil
}
