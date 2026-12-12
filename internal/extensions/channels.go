package extensions

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
)

const (
	maxChannelLine    = 64 << 10
	maxChannelAnswer  = 1 << 20
	maxChannelClients = 8
)

type ChannelDelegate interface {
	HandleChannel(context.Context, Entry, ChannelManifest, string, string) (string, error)
}

type channelBinding struct {
	Entry   Entry
	Channel ChannelManifest
}

func channelList(home string) []channelBinding {
	entries, err := NewStore(home).List()
	if err != nil {
		return nil
	}
	var out []channelBinding
	for _, entry := range entries {
		if !entry.Enabled || entry.API < 2 {
			continue
		}
		for _, channel := range entry.Contributes.Channels {
			out = append(out, channelBinding{Entry: entry, Channel: channel})
		}
	}
	return out
}

// telnetChannels is what the loopback listener serves. A channel on another
// driver is served by its own subsystem, and its being here would only stop
// the listener.
func telnetChannels(home string) []channelBinding {
	var out []channelBinding
	for _, binding := range channelList(home) {
		if binding.Channel.Driver == "telnet" {
			out = append(out, binding)
		}
	}
	return out
}

func ChannelsEnabled(home string) bool { return len(telnetChannels(home)) > 0 }

// MessengerBinding is one enabled API 3 channel and the package that serves it.
type MessengerBinding struct {
	Entry   Entry
	Channel ChannelManifest
}

// MessengerChannels is the catalog the messenger subsystem starts from.
func MessengerChannels(home string) []MessengerBinding {
	var out []MessengerBinding
	for _, binding := range channelList(home) {
		if binding.Channel.Driver == "messenger" {
			out = append(out, MessengerBinding(binding))
		}
	}
	return out
}

func MessengerChannelsEnabled(home string) bool { return len(MessengerChannels(home)) > 0 }

// MessengerChannelsAddress names channels rather than listener addresses:
// messenger backends connect out to their platforms.
func MessengerChannelsAddress(home string) string {
	var names []string
	for _, binding := range MessengerChannels(home) {
		names = append(names, binding.Entry.ID+"/"+binding.Channel.ID)
	}
	return strings.Join(names, ", ")
}

func MessengerChannelsFingerprint(home string) string {
	encoded, err := json.Marshal(MessengerChannels(home))
	if err != nil {
		return "unmarshalable"
	}
	return string(encoded)
}

func ChannelsAddress(home string) string {
	var addresses []string
	for _, binding := range telnetChannels(home) {
		addresses = append(addresses, binding.Channel.Listen)
	}
	return strings.Join(addresses, ", ")
}

func ChannelsFingerprint(home string) string {
	encoded, err := json.Marshal(telnetChannels(home))
	if err != nil {
		return "unmarshalable"
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func validateChannelListen(address string) error {
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return errors.New("listen must be a numeric loopback host and port")
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("listen host must be a numeric loopback address")
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return errors.New("listen port must be between 1 and 65535")
	}
	return nil
}

func ServeChannels(ctx context.Context, home string, delegate ChannelDelegate, ready func()) error {
	if delegate == nil {
		return errors.New("extension channel session runtime is unavailable")
	}
	bindings := telnetChannels(home)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type runningChannel struct {
		binding  channelBinding
		listener net.Listener
	}
	var running []runningChannel
	for _, binding := range bindings {
		listener, err := net.Listen("tcp", binding.Channel.Listen)
		if err != nil {
			cancel()
			for _, item := range running {
				_ = item.listener.Close()
			}
			return fmt.Errorf("listen for extension channel %s/%s: %w", binding.Entry.ID, binding.Channel.ID, err)
		}
		running = append(running, runningChannel{binding: binding, listener: listener})
	}
	failures := make(chan error, len(running))
	var wg sync.WaitGroup
	for _, item := range running {
		wg.Add(1)
		go func() {
			defer wg.Done()
			serveTelnet(ctx, item.listener, item.binding.Entry, item.binding.Channel, delegate, failures)
		}()
	}
	if ready != nil {
		ready()
	}
	go func() {
		<-ctx.Done()
		for _, item := range running {
			_ = item.listener.Close()
		}
	}()
	var result error
	select {
	case <-ctx.Done():
	case err := <-failures:
		result = err
		cancel()
	}
	for _, item := range running {
		_ = item.listener.Close()
	}
	wg.Wait()
	return result
}

func serveTelnet(ctx context.Context, listener net.Listener, entry Entry, channel ChannelManifest, delegate ChannelDelegate, failures chan<- error) {
	clients := make(chan struct{}, maxChannelClients)
	var turnMu sync.Mutex
	for {
		connection, err := listener.Accept()
		if err != nil {
			if ctx.Err() == nil {
				select {
				case failures <- fmt.Errorf("accept extension channel %s/%s: %w", entry.ID, channel.ID, err):
				default:
				}
			}
			return
		}
		select {
		case clients <- struct{}{}:
			go func() {
				defer func() { <-clients }()
				handleTelnetConnection(ctx, connection, entry, channel, delegate, &turnMu)
			}()
		default:
			_ = connection.Close()
		}
	}
}

func handleTelnetConnection(ctx context.Context, connection net.Conn, entry Entry, channel ChannelManifest, delegate ChannelDelegate, turnMu *sync.Mutex) {
	defer func() { _ = connection.Close() }()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = connection.Close()
		case <-done:
		}
	}()
	_, _ = io.WriteString(connection, "Coddy extension channel "+entry.ID+"/"+channel.ID+". One line is one prompt.\r\n")
	scanner := bufio.NewScanner(connection)
	scanner.Buffer(make([]byte, 4096), maxChannelLine)
	for scanner.Scan() {
		text := strings.TrimSpace(stripTelnetNegotiation(scanner.Bytes()))
		if text == "" {
			continue
		}
		if text == "/quit" || text == "/exit" {
			return
		}
		turnMu.Lock()
		answer, err := delegate.HandleChannel(ctx, entry, channel, connection.RemoteAddr().String(), text)
		turnMu.Unlock()
		if err != nil {
			answer = "Error: " + err.Error()
		}
		if answer == "" {
			continue
		}
		if len(answer) > maxChannelAnswer {
			answer = answer[:maxChannelAnswer]
		}
		_, _ = io.WriteString(connection, strings.ReplaceAll(answer, "\n", "\r\n")+"\r\n")
	}
}

func stripTelnetNegotiation(input []byte) string {
	out := make([]byte, 0, len(input))
	for i := 0; i < len(input); {
		if input[i] != 255 {
			out = append(out, input[i])
			i++
			continue
		}
		if i+1 >= len(input) {
			break
		}
		command := input[i+1]
		i += 2
		if command == 255 {
			out = append(out, 255)
			continue
		}
		if command >= 251 && command <= 254 && i < len(input) {
			i++
		}
	}
	return string(out)
}
