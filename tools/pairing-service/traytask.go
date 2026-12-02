package main

import (
	"bytes"
	"encoding/xml"
	"strings"
	"unicode/utf16"
)

const trayTaskName = "Moonlight Pairing Service Tray"

func trayArguments(url string) string {
	return `-tray "` + url + `"`
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// The task: at every sign-in, for each member of Users (S-1-5-32-545), as
// that user without elevation.
func trayTaskXML(program, dir, url string) string {
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>Tray icon of the Moonlight pairing service</Description></RegistrationInfo>
  <Triggers><LogonTrigger><Enabled>true</Enabled></LogonTrigger></Triggers>
  <Principals><Principal id="Users"><GroupId>S-1-5-32-545</GroupId><RunLevel>LeastPrivilege</RunLevel></Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>Parallel</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Enabled>true</Enabled>
  </Settings>
  <Actions Context="Users">
    <Exec>
      <Command>` + xmlEscape(program) + `</Command>
      <Arguments>` + xmlEscape(trayArguments(url)) + `</Arguments>
      <WorkingDirectory>` + xmlEscape(dir) + `</WorkingDirectory>
    </Exec>
  </Actions>
</Task>
`
}

func utf16WithBOM(s string) []byte {
	units := utf16.Encode([]rune(strings.ReplaceAll(s, "\n", "\r\n")))
	out := []byte{0xff, 0xfe}
	for _, u := range units {
		out = append(out, byte(u), byte(u>>8))
	}
	return out
}

// schtasks /xml prints the task as UTF-16 or in the console code page.
func utf8FromTaskXML(data []byte) []byte {
	if len(data) >= 2 && data[0] == 0xff && data[1] == 0xfe || bytes.Count(data, []byte{0}) > len(data)/4 {
		if len(data) >= 2 && data[0] == 0xff && data[1] == 0xfe {
			data = data[2:]
		}
		units := make([]uint16, len(data)/2)
		for i := range units {
			units[i] = uint16(data[2*i]) | uint16(data[2*i+1])<<8
		}
		return []byte(string(utf16.Decode(units)))
	}
	return data
}

// trayTaskMatches tells whether a registered task starts this tray program
// for this address.
func trayTaskMatches(data []byte, program, url string) bool {
	var task struct {
		Exec []struct {
			Command   string `xml:"Command"`
			Arguments string `xml:"Arguments"`
		} `xml:"Actions>Exec"`
	}
	// The declaration names UTF-16, but the text is UTF-8 by now.
	data = bytes.Replace(data, []byte(`encoding="UTF-16"`), []byte(`encoding="UTF-8"`), 1)
	if err := xml.Unmarshal(data, &task); err != nil || len(task.Exec) != 1 {
		return false
	}
	return strings.EqualFold(strings.Trim(task.Exec[0].Command, `"`), program) &&
		strings.TrimSpace(task.Exec[0].Arguments) == trayArguments(url)
}
