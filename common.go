package main

type Window struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	App    string `json:"app"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type Action struct {
	Kind   string `json:"kind"`
	Text   string `json:"text,omitempty"`
	Key    string `json:"key,omitempty"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	X2     int    `json:"x2,omitempty"`
	Y2     int    `json:"y2,omitempty"`
	Amount int    `json:"amount,omitempty"`
}

type Provider struct {
	Vendor   string `json:"vendor"`
	Model    string `json:"model"`
	Endpoint string `json:"endpoint"`
	Key      string `json:"key"`
}
