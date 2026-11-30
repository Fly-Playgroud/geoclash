package proc

import (
	"os"
	"testing"
)

func TestRunning(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if !Running(os.Getpid(), self) {
		t.Errorf("当前进程应被识别为 %s", self)
	}
	if Running(os.Getpid(), "geoclash-not-this-program") {
		t.Error("程序名不同时不应视为同一进程")
	}
	if stopped, err := Stop(os.Getpid(), "geoclash-not-this-program"); stopped || err != nil {
		t.Errorf("程序名不同时不应停止进程：%v, %v", stopped, err)
	}
}
