package keyring

// Configuration registers broker sources and operator-approved external items.
type Configuration struct {
	Managed       string                  `json:"managed"`
	SecretService map[string]string       `json:"secret_service"`
	External      map[string]ExternalItem `json:"external_managed"`
}

type ExternalItem struct {
	Source   string `json:"source"`
	Item     string `json:"item"`
	Owner    string `json:"owner"`
	Space    string `json:"space"`
	Provider string `json:"provider"`
	Purpose  string `json:"purpose"`
}
