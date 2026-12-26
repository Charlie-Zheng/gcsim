package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"runtime/pprof"
	"strconv"
	"strings"

	cryooptstats "github.com/genshinsim/gcsim/cmd/cryo-reso/optstats"
	"github.com/genshinsim/gcsim/pkg/gcs/ast"
	"github.com/genshinsim/gcsim/pkg/model"
	"github.com/genshinsim/gcsim/pkg/sharekey"
	"github.com/genshinsim/gcsim/pkg/simulator"
)

type opts struct {
	config       string
	out          string // file result name
	sample       string // file sample name
	sampleMinDps string // file sample name for the min-DPS run
	sampleMaxDps string // file sample name for the max-DPS run
	cpuprofile   string
	memprofile   string
}

// command line tool; following options are available:
func main() {
	if err := mainImpl(); err != nil {
		log.Fatal(err)
	}
}

func mainImpl() error {
	var opt opts
	var version bool
	flag.BoolVar(&version, "version", false, "check gcsim version (git hash)")
	flag.StringVar(&opt.config, "c", "config.txt", "which profile to use")
	flag.StringVar(&opt.out, "out", "", "output result to file? supply file path (otherwise empty string for disabled). default disabled")
	flag.StringVar(&opt.sample, "sample", "", "create sample result. supply file path (otherwise empty string for disabled). default disabled")
	flag.StringVar(&opt.sampleMinDps, "sampleMinDps", "", "create sample result for the min-DPS run. supply file path (otherwise empty string for disabled). default disabled")
	flag.StringVar(&opt.sampleMaxDps, "sampleMaxDps", "", "create sample result for the max-DPS run. supply file path (otherwise empty string for disabled). default disabled")
	flag.StringVar(&opt.cpuprofile, "cpuprofile", "", `write cpu profile to a file. supply file path (otherwise empty string for disabled). 
can be viewed in the browser via "go tool pprof -http=localhost:3000 cpu.prof" (insert your desired host/port/filename, requires Graphviz)`)
	flag.StringVar(&opt.memprofile, "memprofile", "", `write memory profile to a file. supply file path (otherwise empty string for disabled). 
can be viewed in the browser via "go tool pprof -http=localhost:3000 mem.prof" (insert your desired host/port/filename, requires Graphviz)`)

	flag.Parse()

	_, err := os.Stat(opt.config)
	usedCLI := false
	flag.Visit(func(f *flag.Flag) {
		usedCLI = true
	})
	if errors.Is(err, os.ErrNotExist) && !usedCLI {
		fmt.Printf("The file %s does not exist.\n", opt.config)
		fmt.Println("What is the filepath of the config you would like to run?")
		in := bufio.NewReader(os.Stdin)
		line, _ := in.ReadString('\n')
		opt.config = strings.TrimSpace(line)
	}

	if opt.cpuprofile != "" {
		f, err := os.Create(opt.cpuprofile)
		if err != nil {
			return fmt.Errorf("could not create CPU profile: %w", err)
		}
		defer f.Close() // error handling omitted for example
		if err := pprof.StartCPUProfile(f); err != nil {
			return fmt.Errorf("could not start CPU profile: %w", err)
		}
		defer pprof.StopCPUProfile()
	}

	if version {
		fmt.Println(simulator.Version())
		return nil
	}

	key := sharekey.Embedded()
	if env := os.Getenv("GCSIM_SHARE_KEY"); key == nil && env != "" {
		key, err = sharekey.Parse(env)
		if err != nil {
			return err
		}
	}

	simopt := simulator.Options{
		ConfigPath:       opt.config,
		ResultSaveToPath: opt.out,
	}

	// TODO: should perform the config parsing here and then share the parsed results between run & sample
	var res *model.SimulationResult

	cfg, err := simulator.ReadConfig(opt.config)
	if err != nil {
		return err
	}
	file := ast.NewFile()
	simcfg, gcsl, err := simulator.Parse(file, cfg)
	if err != nil {
		return err
	}
	damageStats := cryooptstats.NewDamageAggBuffer(simcfg)
	res, err = cryooptstats.RunWithConfigCustomStats(
		context.Background(),
		cfg,
		file,
		simcfg,
		gcsl,
		simopt,
		simulator.CryptoRandSeed(),
		cryooptstats.CryoResoUptimeStat,
		damageStats.Add,
	)
	if err != nil {
		return err
	}
	var data []byte
	data, _, err = res.SignedJSON(key)
	if err != nil {
		return err
	}
	fmt.Println(res.PrettyPrint())

	err = saveResult(data, simopt.ResultSaveToPath, simopt.GZIPResult)
	if err != nil {
		return err
	}

	if opt.sample != "" {
		err := parseStrSeedAndWriteSample(
			res.SampleSeed,
			opt.sample,
			opt.config,
			false,
			simopt,
		)
		if err != nil {
			return err
		}
	}

	if opt.sampleMinDps != "" {
		err := parseStrSeedAndWriteSample(
			res.Statistics.MinSeed,
			opt.sampleMinDps,
			opt.config,
			false,
			simopt,
		)
		if err != nil {
			return err
		}
	}

	if opt.sampleMaxDps != "" {
		err := parseStrSeedAndWriteSample(
			res.Statistics.MaxSeed,
			opt.sampleMaxDps,
			opt.config,
			false,
			simopt,
		)
		if err != nil {
			return err
		}
	}

	fmt.Println("Cryo Resonance Affected % of DMG:")
	for i, uptime := range damageStats.AffectedDmg {
		fmt.Printf("%15s: %.2f%%\n", res.CharacterDetails[i].Name, uptime*100)
	}

	if opt.memprofile != "" {
		f, err := os.Create(opt.memprofile)
		if err != nil {
			return fmt.Errorf("could not create memory profile: %w", err)
		}
		defer f.Close() // error handling omitted for example
		if err := pprof.WriteHeapProfile(f); err != nil {
			return fmt.Errorf("could not write memory profile: %w", err)
		}
	}

	return nil
}

func parseStrSeedAndWriteSample(seedStr, outputPath, config string, gz bool, simopt simulator.Options) error {
	seed, err := strconv.ParseUint(seedStr, 10, 64)
	if err != nil {
		return err
	}

	return writeSample(seed, outputPath, config, gz, simopt)
}

func writeSample(seed uint64, outputPath, config string, gz bool, simopt simulator.Options) error {
	cfg, err := simulator.ReadConfig(config)
	if err != nil {
		return err
	}

	sample, err := simulator.GenerateSampleWithSeed(cfg, seed, simopt)
	if err != nil {
		return err
	}
	sample.Save(outputPath, gz)
	fmt.Printf("Generated sample with seed %v to %s\n", seed, outputPath)

	return nil
}

func saveResult(data []byte, path string, gz bool) error {
	if path == "" {
		return nil
	}

	return model.WriteJSON(path, data, gz)
}
