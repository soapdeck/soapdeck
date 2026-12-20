package soapclient

import (
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/jcmturner/gokrb5/v8/client"
	"github.com/jcmturner/gokrb5/v8/config"
	"github.com/jcmturner/gokrb5/v8/spnego"
)

func setKerberos(req *http.Request, a Auth) error {
	if a.Username == "" || a.Password == "" {
		return fmt.Errorf("enter a username and password")
	}
	file := os.Getenv("KRB5_CONFIG")
	if file == "" {
		file = "/etc/krb5.conf"
	}
	cfg, err := config.Load(file)
	if err != nil {
		return fmt.Errorf("check KRB5_CONFIG: %w", err)
	}
	realm, user := splitDomain(a.Username, "")
	if realm == "" {
		realm = a.Domain
	}
	if realm == "" {
		realm = cfg.LibDefaults.DefaultRealm
	}
	if realm == "" || user == "" {
		return fmt.Errorf("enter a principal and realm")
	}
	cl := client.NewWithPassword(user, realm, a.Password, cfg)
	defer cl.Destroy()
	return spnego.SetSPNEGOHeader(cl, req, "HTTP/"+strings.ToLower(req.URL.Hostname()))
}
