package machine

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
)

var (
	signalContext = context.Background()
	stopSignals   = context.CancelFunc(func() {})
	pauseUnit     = time.Second
	logWriter     = io.Writer(os.Stderr)
	// awsConfig is the configuration that LoadAWS and UseAWSConfig install for the AWS calls.
	awsConfig *aws.Config
)

// Start makes the context that SIGINT, SIGTERM, and SIGHUP cancel, under which every call runs
// that a signal may interrupt.
func Start() {
	signalContext, stopSignals = signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
}

// Stop restores the default handling of the signals that Start catches.
func Stop() {
	stopSignals()
}

// callContext returns the context of one call. A detached call runs whatever signal arrives and
// ends after timeoutSeconds, and the others end at a signal.
func callContext(detached bool, timeoutSeconds int) (context.Context, context.CancelFunc) {
	if detached {
		return context.WithTimeout(context.WithoutCancel(signalContext), time.Duration(timeoutSeconds)*time.Second)
	}
	return context.WithCancel(signalContext)
}

func failureOf(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func ReadFile(path string) (string, bool) {
	content, err := os.ReadFile(path)
	return string(content), err == nil
}

func Log(text string) {
	fmt.Fprintln(logWriter, text)
}

func WriteStdout(text string) bool {
	_, err := io.WriteString(os.Stdout, text)
	return err == nil
}

// Pause waits for the given number of seconds and reports whether the wait ran to its end. A signal ends a wait
// that is not detached at once, and a detached wait runs to its end whatever arrives.
func Pause(seconds int, detached bool) bool {
	timer := time.NewTimer(time.Duration(seconds) * pauseUnit)
	defer timer.Stop()
	if detached {
		<-timer.C
		return true
	}
	select {
	case <-timer.C:
		return true
	case <-signalContext.Done():
		return false
	}
}

// Now returns the time in seconds since the Unix epoch.
func Now() int {
	return int(time.Now().Unix())
}

func SHA256(data []byte) []byte {
	digest := sha256.Sum256(data)
	return digest[:]
}

// RandomBytes returns n bytes from the operating system's random number generator.
func RandomBytes(n int) ([]byte, bool) {
	random := make([]byte, n)
	_, err := rand.Read(random)
	return random, err == nil
}

// UseAWSConfig has the AWS calls use config, as a test's fake account does.
func UseAWSConfig(config aws.Config) {
	awsConfig = &config
}

// UsePauseUnit makes each second of a Pause last unit, so a test's waits end at once.
func UsePauseUnit(unit time.Duration) {
	pauseUnit = unit
}

// UseLog has Log write to writer in place of standard error.
func UseLog(writer io.Writer) {
	logWriter = writer
}
