package main

import (
	"os"
	"testing"
)

func TestProfileConcurrentWriter(t *testing.T) {
	module(t, "profile", map[string]string{"p_test.go": `package p
 import("testing"; "os")
 func init(){if err:=os.WriteFile("late.cpu",[]byte("mine"),0600);err!=nil{panic(err)}}
 func TestPass(t *testing.T){}`})
	if err := run([]string{"profile", "-cpu", "late.cpu", "."}); err == nil {
		t.Error("accepted a conflicting writer")
	}
	if b, err := os.ReadFile("late.cpu"); err != nil || string(b) != "mine" {
		t.Fatal("overwrote the concurrent file", err)
	}
}
