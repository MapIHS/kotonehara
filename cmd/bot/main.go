package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/MapIHS/kotonehara/internal/cai"
	"github.com/MapIHS/kotonehara/internal/commands"
	"github.com/MapIHS/kotonehara/internal/devices"
	"github.com/MapIHS/kotonehara/internal/infra/config"
	dbInfra "github.com/MapIHS/kotonehara/internal/infra/db"
	"github.com/MapIHS/kotonehara/internal/infra/store"
	"github.com/MapIHS/kotonehara/internal/menfess"
	"github.com/MapIHS/kotonehara/internal/quota"
	"github.com/MapIHS/kotonehara/internal/rpg"
	"github.com/mdp/qrterminal"
	"github.com/subosito/gotenv"

	_ "github.com/MapIHS/kotonehara/internal/handlers"

	_ "github.com/lib/pq"
	_ "modernc.org/sqlite"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"
)

func init() { _ = gotenv.Load() }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg := config.Load()

	db, err := dbInfra.Connect(ctx, dbInfra.Config{
		Driver:       cfg.DBDriver,
		URL:          cfg.DBURL,
		MaxOpenConns: cfg.DBMaxOpenConns,
		MaxIdleConns: cfg.DBMaxIdleConns,
		ConnMaxIdle:  5 * time.Minute,
		ConnMaxLife:  30 * time.Minute,
	})

	if err != nil {
		log.Fatal(err)
	}

	defer db.Close()
	store.InitDB(db)
	menfessCtx, cancelMenfess := context.WithTimeout(ctx, 30*time.Second)
	anonymous, err := menfess.New(menfessCtx, db)
	cancelMenfess()
	if err != nil {
		log.Fatal("menfess init: ", err)
	}
	menfess.SetDefault(anonymous)
	caiCtx, cancelCAI := context.WithTimeout(ctx, 30*time.Second)
	characters, err := cai.New(caiCtx, db)
	cancelCAI()
	if err != nil {
		log.Fatal("cai init: ", err)
	}
	cai.SetDefault(characters)
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			pruneCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			err := characters.Prune(pruneCtx)
			if e := store.CleanAIMemory(pruneCtx); e != nil && ctx.Err() == nil {
				log.Printf("ai cleanup: %v", e)
			}
			cancel()
			if err != nil && ctx.Err() == nil {
				log.Printf("cai cleanup: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			cleanupCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := anonymous.Prune(cleanupCtx)
			cancel()
			if err != nil && ctx.Err() == nil {
				log.Printf("menfess cleanup: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	dbLog := waLog.Stdout("Database", "INFO", true)
	container := sqlstore.NewWithDB(db.DB, cfg.DBDriver, dbLog)

	upCtx, cancel := context.WithTimeout(ctx, 30*time.Second)

	if err := container.Upgrade(upCtx); err != nil {
		cancel()
		log.Fatal("upgrade store: ", err)
	}
	cancel()

	// Initialize quota system
	migrationCtx, cancelMigration := context.WithTimeout(ctx, 2*time.Minute)
	defer cancelMigration()
	if err := quota.Migrate(migrationCtx, db); err != nil {
		log.Fatal("quota migrate: ", err)
	}
	if err := quota.MigrateIdentityAliases(migrationCtx, db); err != nil {
		log.Fatal("quota identity migration: ", err)
	}
	if err := store.MigrateAFKIdentities(migrationCtx); err != nil {
		log.Fatal("AFK identity migration: ", err)
	}
	quota.Init(db, cfg.FreeDailyLimit, cfg.Owners, cfg.QuotaFailOpen)
	commands.SetQuotaCheck(quota.Global().CheckIdentity)
	log.Printf("quota: free daily limit = %d (0 = unlimited), fail-open = %t", cfg.FreeDailyLimit, cfg.QuotaFailOpen)

	var game *rpg.Service
	rpgConfig := rpg.HTTPConfig{PublicURL: cfg.RPGPublicURL, GatewaySecret: cfg.RPGGatewaySecret, ListenAddr: cfg.RPGListenAddr}
	if cfg.RPGEnabled {
		if err := rpgConfig.Validate(); err != nil {
			log.Fatal("RPG config: ", err)
		}
		rpgCtx, cancelRPG := context.WithTimeout(ctx, 30*time.Second)
		game, err = rpg.New(rpgCtx, db)
		cancelRPG()
		if err != nil {
			log.Fatal("RPG init: ", err)
		}
		rpg.SetDefault(game)
	}
	// Heroku routes only to web dynos bound to PORT. Keep a health listener
	// available even when the optional RPG feature is disabled.
	if cfg.RPGEnabled || strings.TrimSpace(os.Getenv("PORT")) != "" {
		server, err := rpg.StartHTTP(game, rpgConfig)
		if err != nil {
			log.Fatal("RPG HTTP: ", err)
		}
		defer rpg.ShutdownHTTP(server)
		log.Printf("HTTP listening on %s (RPG enabled: %t)", cfg.RPGListenAddr, cfg.RPGEnabled)
	}

	d := devices.New(container, cfg, ctx)
	dev, err := d.GetDefaultDevice(ctx)
	if err != nil {
		log.Fatal("get default device: ", err)
	}

	client := d.NewClient(dev)

	client.PrePairCallback = func(jid types.JID, platform, businessName string) bool {
		fmt.Printf("Pairing request from %s (platform: %s, business: %s)\n", jid, platform, businessName)
		return true
	}
	if client.Store.ID == nil {
		loginCtx, cancelLogin := context.WithTimeout(ctx, 5*time.Minute)
		defer cancelLogin()

		qrChan, qrErr := client.GetQRChannel(loginCtx)
		if qrErr != nil {
			log.Fatal("buat channel login: ", qrErr)
		}
		if err = client.Connect(); err != nil {
			log.Fatal("connect WhatsApp: ", err)
		}

		if cfg.LoginMethod == "pairing" {
			if cfg.PairingPhoneNumber == "" {
				log.Fatal("LOGIN_METHOD=pairing butuh PAIRING_PHONE_NUMBER (nomor internasional tanpa '+', contoh 6281234567890)")
			}
			err = runPairingLogin(loginCtx, client, qrChan, cfg.PairingPhoneNumber)
		} else {
			err = runQRLogin(loginCtx, qrChan)
		}
		if err != nil && ctx.Err() == nil {
			log.Fatal("login WhatsApp: ", err)
		}
	} else if err = client.Connect(); err != nil {
		log.Fatal("connect WhatsApp: ", err)
	}

	<-ctx.Done()

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancelShutdown()
	if err := d.Shutdown(shutdownCtx); err != nil {
		log.Printf("graceful shutdown command: %v", err)
	}
	client.Disconnect()
}

func runPairingLogin(ctx context.Context, client *whatsmeow.Client, qrChan <-chan whatsmeow.QRChannelItem, phoneNumber string) error {
	pairRequested := false
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case evt, ok := <-qrChan:
			if !ok {
				return fmt.Errorf("channel login tertutup sebelum pairing berhasil")
			}
			switch evt.Event {
			case whatsmeow.QRChannelSuccess.Event:
				return nil
			case whatsmeow.QRChannelTimeout.Event:
				return fmt.Errorf("kode pairing kedaluwarsa")
			case whatsmeow.QRChannelEventError:
				return fmt.Errorf("pairing ditolak: %w", evt.Error)
			case whatsmeow.QRChannelEventCode:
				if pairRequested {
					continue
				}
			default:
				if strings.HasPrefix(evt.Event, "err-") {
					return fmt.Errorf("pairing gagal: %s", evt.Event)
				}
				fmt.Println("Login event:", evt.Event)
				continue
			}

			code, err := client.PairPhone(ctx, phoneNumber, true, whatsmeow.PairClientChrome, "Chrome (Windows)")
			if err != nil {
				return fmt.Errorf("minta kode pairing: %w", err)
			}
			pairRequested = true
			fmt.Println("Masukkan kode ini di HP: WhatsApp > Perangkat Tertaut > Tautkan dengan nomor telepon.")
			fmt.Println("Kode pairing:", code)
		}
	}
}

func runQRLogin(ctx context.Context, qrChan <-chan whatsmeow.QRChannelItem) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case evt, ok := <-qrChan:
			if !ok {
				return fmt.Errorf("channel login tertutup sebelum QR berhasil dipindai")
			}
			switch evt.Event {
			case whatsmeow.QRChannelSuccess.Event:
				return nil
			case whatsmeow.QRChannelTimeout.Event:
				return fmt.Errorf("QR login kedaluwarsa")
			case whatsmeow.QRChannelEventError:
				return fmt.Errorf("QR login ditolak: %w", evt.Error)
			case whatsmeow.QRChannelEventCode:
				qrterminal.GenerateHalfBlock(evt.Code, qrterminal.L, os.Stdout)
				fmt.Println("Scan QR ini via WhatsApp.")
				fmt.Println(evt.Code)
			default:
				if strings.HasPrefix(evt.Event, "err-") {
					return fmt.Errorf("QR login gagal: %s", evt.Event)
				}
				fmt.Println("Login event:", evt.Event)
			}
		}
	}
}
