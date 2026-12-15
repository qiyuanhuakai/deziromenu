// This private, single-use test worker can reply with a broken frame,
// terminate early or stall. It never runs plugin code.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

func main() {
	// The supervisor sets the working directory to this test executable's
	// temporary directory. Count launches, including short-lived processes.
	f, err := os.OpenFile("worker-starts", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		os.Exit(2)
	}
	if _, err = f.Write([]byte{1}); err != nil {
		os.Exit(2)
	}
	if err = f.Close(); err != nil {
		os.Exit(2)
	}
	sc := bufio.NewScanner(os.Stdin)
	if !sc.Scan() {
		os.Exit(2)
	}
	fmt.Println(sc.Text())
	if !sc.Scan() {
		os.Exit(2)
	}
	var job struct {
		Method string `json:"method"`
		ID     string `json:"id"`
		Params struct {
			Handler string         `json:"handler"`
			Args    map[string]any `json:"args"`
		} `json:"params"`
	}
	for {
		if json.Unmarshal(sc.Bytes(), &job) != nil || job.ID == "" {
			os.Exit(2)
		}
		if job.Method != "module" {
			break
		}
		if !sc.Scan() {
			os.Exit(2)
		}
	}
	prefix := fmt.Sprintf(`{"v":1,"id":%q,`, job.ID)
	good := prefix + `"method":"result","result":{"outcome":{"type":"text","text":"ok"}}}`
	if job.Method == "validate" || job.Method == "query" {
		if job.Params.Args["text"] == "wait" {
			if os.WriteFile("awaiting-cancel", nil, 0600) != nil || !sc.Scan() {
				os.Exit(2)
			}
			fmt.Println(strings.Replace(good, `"ok"`, `"late"`, 1))
			return
		}
		fmt.Println(good)
		sc.Scan()
		return
	}
	switch job.Params.Handler {
	case "crash":
		os.Exit(17)
	case "malformed":
		fmt.Println(prefix)
	case "oversize":
		fmt.Println(strings.Repeat("x", 1<<20))
	case "duplicate":
		fmt.Println(prefix + `"method":"host_call","method":"result","result":{"outcome":{"type":"text"}}}`)
	case "extra":
		fmt.Println(prefix + `"method":"result","result":{"outcome":{"type":"text","unsupported":true}}}`)
	case "mixed":
		fmt.Println(prefix + `"method":"host_call","host_call":{"capability":"example"},"seq":1,"result":{"outcome":{"type":"text"}}}`)
	case "contradiction":
		fmt.Println(prefix + `"method":"result","result":{"outcome":{"type":"text"}},"error":"invalid"}`)
	case "session":
		fmt.Println(prefix + `"method":"result","result":{"outcome":{"type":"text","session":"foreign"}}}`)
	case "sequence":
		fmt.Println(prefix + `"method":"host_call","host_call":{"capability":"example"},"seq":3}`)
	case "wrong":
		fmt.Println(`{"v":1,"id":"other","method":"result","result":{"outcome":{"type":"text"}}}`)
	case "hang":
		time.Sleep(30 * time.Second)
	case "crash_after_result":
		fmt.Println(good)
		sc.Scan()
		os.Exit(17)
	case "ok", "trim":
		fmt.Println(good)
	default:
		os.Exit(2)
	}
	sc.Scan()
}
