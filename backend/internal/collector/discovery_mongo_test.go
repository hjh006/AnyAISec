package collector

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestDiscoveryMongoDeploymentURIs(t *testing.T) {
	for _, dsn := range []string{
		"mongodb://reader:example@127.0.0.1:27017/inventory?authSource=admin",
		"mongodb://mongo-a.example.test:27017,mongo-b.example.test:27018/inventory?replicaSet=inventory",
		"mongodb://[::1]:27017,[::2]:27018/inventory?replicaSet=inventory",
		"mongodb+srv://cluster.example.test/inventory?retryWrites=true&w=majority&appName=inventory",
	} {
		if _, _, err := mongoDiscoveryURI(dsn, "inventory"); err != nil {
			t.Errorf("valid MongoDB deployment URI: %v", err)
		}
	}
	for _, dsn := range []string{
		"mongodb+srv://cluster.example.test:27017/inventory",
		"mongodb+srv://cluster.example.test,other.example.test/inventory",
		"mongodb+srv://127.0.0.1/inventory",
		"mongodb://mongo.example.test/other",
		"mongodb://mongo.example.test/inventory#other",
		"mongodb://mongo.example.test/inventory?tls=false",
		"mongodb://mongo.example.test/inventory?ssl=false",
		"mongodb://mongo.example.test/inventory?tlsInsecure=true",
		"mongodb://mongo.example.test/inventory?authSource=admin&AuthSource=other",
		"mongodb://mongo.example.test/inventory?authSource=%",
	} {
		if _, _, err := mongoDiscoveryURI(dsn, "inventory"); err == nil {
			t.Error("accepted out-of-scope or insecure MongoDB URI")
		}
	}
}

func TestDiscoveryMongoConnectionSecurityByTopology(t *testing.T) {
	for _, test := range []struct {
		name, dsn                        string
		insecure, localDocker, plaintext bool
	}{
		{"loopback fixture", "mongodb://127.0.0.1/inventory", true, false, true},
		{"fixed docker fixture", "mongodb://mongodb:27017/inventory", false, true, true},
		{"secure by default", "mongodb://127.0.0.1/inventory", false, false, false},
		{"explicit TLS", "mongodb://127.0.0.1/inventory?TLS=true", true, false, false},
		{"replica from one loopback seed", "mongodb://127.0.0.1/inventory?replicaSet=rs1", true, false, false},
		{"multiple loopback seeds", "mongodb://127.0.0.1:27017,127.0.0.1:27018/inventory", true, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			opts, err := mongoDiscoveryOptions(test.dsn, "inventory", test.insecure, test.localDocker)
			if err != nil {
				t.Fatal(err)
			}
			if err = opts.Validate(); err != nil {
				t.Fatal(err)
			}
			if opts.RetryWrites == nil || *opts.RetryWrites {
				t.Fatal("discovery must disable retryable writes")
			}
			if test.plaintext {
				if opts.TLSConfig != nil || opts.Direct == nil || !*opts.Direct {
					t.Fatal("plaintext fixture must stay on its configured peer")
				}
			} else if opts.TLSConfig == nil || opts.TLSConfig.MinVersion != tls.VersionTLS12 ||
				opts.TLSConfig.InsecureSkipVerify || opts.TLSConfig.ServerName != "" {
				t.Fatal("TLS must verify the name of each actual peer")
			}
		})
	}
}

type offlineMongoDialer struct{}

func (offlineMongoDialer) DialContext(context.Context, string, string) (net.Conn, error) {
	return nil, errors.New("synthetic-mongo-error")
}

func TestDiscoveryMongoNeverOpensDriverLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "driver.log")
	t.Setenv("MONGODB_LOG_PATH", path)
	t.Setenv("MONGODB_LOG_ALL", "debug")
	opts, err := mongoDiscoveryOptions("mongodb://127.0.0.1:27017/inventory", "inventory", true, false)
	if err != nil {
		t.Fatal(err)
	}
	client, err := mongo.Connect(opts.SetDialer(offlineMongoDialer{}))
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Disconnect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("MongoDB driver opened an external log destination")
	}
}
