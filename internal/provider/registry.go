package provider

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
)

// Registry holds all registered webhook providers.
type Registry struct {
	providers map[string]Provider
}

// NewRegistry builds the default registry containing all supported public providers.
// Pass an SSRF-safe http.Client for providers that fetch verification certificates (AWS SNS/SES).
func NewRegistry(httpClient *http.Client) *Registry {
	r := &Registry{providers: make(map[string]Provider)}
	ses := NewSESProvider("ses", "Email", httpClient)
	sns := NewSESProvider("sns", "Cloud", httpClient)

	for _, p := range []Provider{
		&StripeProvider{},
		&SignalWireProvider{},
		&LobProvider{},
		ses,
		sns,
		&MailgunProvider{},
		&ResendProvider{},
		&RampProvider{},
		&LinearProvider{},
		&GitHubProvider{},
		&RustrakProvider{},
		&AuthorizeNetProvider{},
		&TellerProvider{},
		&JobberProvider{},
		&MercuryProvider{},
		&Beds24Provider{},
		&CrispProvider{},
		&WhatConvertsProvider{},
		&RentvineProvider{},
		&VisiSignProvider{},
		&VisiBooksProvider{},
		&GenericProvider{},
	} {
		r.Register(p)
	}
	return r
}

// Register adds or replaces a provider in the registry.
func (r *Registry) Register(p Provider) {
	r.providers[strings.ToLower(p.Name())] = p
}

// Get returns the provider for the given name (case-insensitive).
func (r *Registry) Get(name string) (Provider, error) {
	p, ok := r.providers[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return nil, fmt.Errorf("unknown provider: %s", name)
	}
	return p, nil
}

// Names returns all registered provider names sorted alphabetically.
func (r *Registry) Names() []string {
	names := make([]string, 0, len(r.providers))
	for name := range r.providers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Categories returns a provider -> category mapping for UI display.
func (r *Registry) Categories() map[string]string {
	out := make(map[string]string, len(r.providers))
	for name, p := range r.providers {
		out[name] = p.Category()
	}
	return out
}
