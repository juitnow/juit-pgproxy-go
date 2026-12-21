package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	showConfig := flag.Bool("show-config", false, "Print the configuration and exit")
	flag.Parse()
	if flag.NArg() > 1 {
		flag.Usage()
		os.Exit(2)
	}

	config, err := loadConfig(flag.Arg(0))
	if err == nil && *showConfig {
		err = config.show(os.Stdout)
	}
	if err != nil {
		fmt.Printf("[ERROR] %v\n", err)
		os.Exit(1)
	}
}
