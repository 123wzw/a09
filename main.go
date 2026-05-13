package main

import (
	"k8ssync/cmd"
	"k8ssync/pkg/logger"
)

func main() {
	logger.InitLogger()
	cmd.Execute()
}
