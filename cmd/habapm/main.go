package main

import (
        "fmt"
        "log"
        "os"
)

func main() {
        if err := run(); err != nil {
                log.Println("FATAL", err.Error())
                os.Exit(1)
        }
}

func run() error {
        fmt.Println("Haba!")
        return nil
}

