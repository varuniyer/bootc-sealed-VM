package main

func (b *builder) makeCommand(arguments ...string) []string {
	return append([]string{"make", "-j" + b.jobs}, arguments...)
}
