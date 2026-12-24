package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"syscall"
)

// The constants are those of the kernel's linux/genetlink.h and linux/devlink.h.
const (
	genericControlFamily   = 16
	controlGetFamily       = 3
	controlFamilyID        = 1
	controlFamilyName      = 2
	devlinkReload          = 37
	devlinkParamSet        = 39
	devlinkBusName         = 1
	devlinkDeviceName      = 2
	devlinkParamName       = 81
	devlinkParamType       = 83
	devlinkParamValueData  = 86
	devlinkParamValueCMode = 87
	devlinkParamTypeFlag   = 6
	devlinkCModeDriverInit = 1
	netlinkHeaderLength    = 16
	genericHeaderLength    = 4
	attributeHeaderLength  = 4
)

// attribute returns a netlink attribute, padded to the next multiple of 4 bytes.
func attribute(kind uint16, value []byte) []byte {
	length := attributeHeaderLength + len(value)
	out := binary.NativeEndian.AppendUint16(nil, uint16(length))
	out = binary.NativeEndian.AppendUint16(out, kind)
	out = append(out, value...)
	return append(out, make([]byte, -length&3)...)
}

func textAttribute(kind uint16, text string) []byte {
	return attribute(kind, append([]byte(text), 0))
}

// genericMessage returns the generic netlink request of the family's command, which the kernel acknowledges.
func genericMessage(family uint16, command uint8, attributes ...[]byte) []byte {
	out := make([]byte, netlinkHeaderLength, 128)
	binary.NativeEndian.PutUint16(out[4:], family)
	binary.NativeEndian.PutUint16(out[6:], syscall.NLM_F_REQUEST|syscall.NLM_F_ACK)
	binary.NativeEndian.PutUint32(out[8:], 1)
	// The generic header is the command, version 1, and two reserved bytes.
	out = append(out, command, 1, 0, 0)
	for _, value := range attributes {
		out = append(out, value...)
	}
	binary.NativeEndian.PutUint32(out, uint32(len(out)))
	return out
}

// netlinkExchange sends the request and returns the replies that precede the kernel's acknowledgment,
// which holds the request's error.
var netlinkExchange = func(request []byte) ([]syscall.NetlinkMessage, error) {
	socket, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, syscall.NETLINK_GENERIC)
	if err != nil {
		return nil, fmt.Errorf("netlink socket: %w", err)
	}
	defer syscall.Close(socket)
	if err := syscall.Sendto(socket, request, 0, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
		return nil, fmt.Errorf("netlink send: %w", err)
	}
	var replies []syscall.NetlinkMessage
	for {
		buffer := make([]byte, 32<<10)
		length, _, err := syscall.Recvfrom(socket, buffer, 0)
		if err != nil {
			return nil, fmt.Errorf("netlink receive: %w", err)
		}
		messages, err := syscall.ParseNetlinkMessage(buffer[:length])
		if err != nil {
			return nil, fmt.Errorf("netlink reply: %w", err)
		}
		for _, message := range messages {
			if message.Header.Type != syscall.NLMSG_ERROR {
				replies = append(replies, message)
				continue
			}
			if len(message.Data) < 4 {
				return nil, errors.New("netlink reply: truncated acknowledgment")
			}
			if number := int32(binary.NativeEndian.Uint32(message.Data)); number != 0 {
				return nil, syscall.Errno(-number)
			}
			return replies, nil
		}
	}
}

// familyID returns the number under which the kernel registered the generic netlink family.
func familyID(name string) (uint16, error) {
	replies, err := netlinkExchange(genericMessage(genericControlFamily, controlGetFamily, textAttribute(controlFamilyName, name)))
	if err != nil {
		return 0, fmt.Errorf("the netlink family %s: %w", name, err)
	}
	for _, reply := range replies {
		for data := reply.Data[min(genericHeaderLength, len(reply.Data)):]; len(data) >= attributeHeaderLength; {
			length := int(binary.NativeEndian.Uint16(data))
			if length < attributeHeaderLength || length > len(data) {
				break
			}
			if binary.NativeEndian.Uint16(data[2:]) == controlFamilyID && length >= attributeHeaderLength+2 {
				return binary.NativeEndian.Uint16(data[attributeHeaderLength:]), nil
			}
			data = data[min(length+(-length&3), len(data)):]
		}
	}
	return 0, fmt.Errorf("the netlink family %s has no number", name)
}

var matchingPaths = filepath.Glob

// enablePHC turns on the PTP hardware clock of the ENA device, which its driver does only as it reloads.
func enablePHC() error {
	const enaDevicePattern = "/sys/bus/pci/drivers/ena/*:*:*"
	devices, err := matchingPaths(enaDevicePattern)
	if err != nil {
		return err
	}
	if len(devices) != 1 {
		return fmt.Errorf("%d paths match %s, not one", len(devices), enaDevicePattern)
	}
	devlink, err := familyID("devlink")
	if err != nil {
		return err
	}
	bus, address := textAttribute(devlinkBusName, "pci"), textAttribute(devlinkDeviceName, filepath.Base(devices[0]))
	// A flag parameter is true when its value attribute is present, and the driver reads it as it initializes.
	_, err = netlinkExchange(genericMessage(devlink, devlinkParamSet, bus, address,
		textAttribute(devlinkParamName, "enable_phc"),
		attribute(devlinkParamValueCMode, []byte{devlinkCModeDriverInit}),
		attribute(devlinkParamType, []byte{devlinkParamTypeFlag}),
		attribute(devlinkParamValueData, nil)))
	if err != nil {
		return fmt.Errorf("setting enable_phc: %w", err)
	}
	if _, err := netlinkExchange(genericMessage(devlink, devlinkReload, bus, address)); err != nil {
		return fmt.Errorf("reloading the driver: %w", err)
	}
	return nil
}
