package models

type RuntimeLogEntry struct {
	Seq      int64  `json:"seq"`
	Time     int64  `json:"time"`
	Level    string `json:"level"`
	Module   string `json:"module"`
	Exchange string `json:"exchange"`
	Account  string `json:"account"`
	Message  string `json:"message"`
	Repeat   int    `json:"repeat"`
}
