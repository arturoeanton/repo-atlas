package detect

import (
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// A stub the container injects is a client: the calls on it are gRPC calls
// of that service, also behind «withDeadlineAfter(…)».
func TestJavaInjectedGrpcStub(t *testing.T) {
	files := map[string]string{
		"src/main/java/shop/App.java": `package shop;
@SpringBootApplication
@ImportGrpcClients(target = "product-catalog", types = ProductCatalogServiceBlockingStub.class)
public class App {}
`,
		"src/main/java/shop/RecommendationService.java": `package shop;
import shop.ProductCatalogServiceGrpc.ProductCatalogServiceBlockingStub;

@Service
public class RecommendationService {
  private final ProductCatalogServiceBlockingStub productCatalog;
  private final List<String> cachedIds = new ArrayList<>();

  public RecommendationService(ProductCatalogServiceBlockingStub productCatalog) {
    this.productCatalog = productCatalog;
  }

  private List<String> fetchProductIds() {
    return productCatalog.withDeadlineAfter(2, TimeUnit.SECONDS)
        .listProducts(Empty.getDefaultInstance()).getProductsList();
  }
}
`,
	}
	protos := ProtoIndex{"ProductCatalogService": {{Name: "ListProducts"}, {Name: "GetProduct"}}}
	r := runSrcWith(t, files, func(in *Input) { in.Protos = protos })
	var rpc *model.Outbound
	for i, o := range r.Outbounds {
		if o.Kind == model.OutGRPC && o.RPC == "ListProducts" {
			rpc = &r.Outbounds[i]
		}
	}
	if rpc == nil {
		t.Fatalf("sin llamada gRPC: %+v", r.Outbounds)
	}
	if rpc.Service != "ProductCatalogService" || rpc.Host != "product-catalog" || rpc.Evidence.Line != 14 || rpc.FromFunc == "" {
		t.Errorf("%+v", *rpc)
	}
	// Without the service in the workspace's protos a field named …Stub says nothing.
	r = runSrcWith(t, files, func(in *Input) { in.Protos = ProtoIndex{"Other": {{Name: "ListProducts"}}} })
	for _, o := range r.Outbounds {
		if o.Kind == model.OutGRPC {
			t.Errorf("cliente inventado: %+v", o)
		}
	}
}

// A call on a Spring Data repository is the database by its declared type:
// the @Query's tables (an entity of a JPQL query becomes its table), or
// the repository's entity for a derived query.
func TestSpringDataRepositoryByType(t *testing.T) {
	r := runSrc(t, map[string]string{
		"src/main/java/bank/Transaction.java": `package bank;
@Entity
@Table(name = "TRANSACTIONS")
public class Transaction {}
`,
		"src/main/java/bank/TransactionRepository.java": `package bank;
@Repository
public interface TransactionRepository extends CrudRepository<Transaction, Long> {
    @Query(value = "SELECT SUM(AMOUNT) FROM LEDGER l "
        + " WHERE (TO_ACCT = ?1)", nativeQuery = true)
    Long findBalance(String accountNum);

    @Query("SELECT t FROM Transaction t WHERE t.transactionId > ?1")
    List<Transaction> findLatest(long latest);

    List<Transaction> findByOwner(String owner);
}
`,
		"src/main/java/bank/BalanceCache.java": `package bank;
public class BalanceCache {
    @Autowired
    private TransactionRepository dbRepo;
    private Helper helper;

    public Long load(String id) { return dbRepo.findBalance(id); }
    public Object latest() { return dbRepo.findLatest(3); }
    public Object mine(String o) { return dbRepo.findByOwner(o); }
    public void purge(Transaction t) { dbRepo.delete(t); }
    public Object other() { return helper.findBalance("x"); }
}
`,
	})
	got := map[string]string{}
	for _, o := range r.Outbounds {
		if o.Kind == model.OutDB {
			got[o.Method] = strings.Join(o.Tables, ",") + " " + o.Access
		}
	}
	want := map[string]string{"findBalance": "LEDGER read", "findLatest": "TRANSACTIONS read", "findByOwner": "TRANSACTIONS read", "delete": "TRANSACTIONS write"}
	for k, v := range want {
		if !strings.EqualFold(got[k], v) {
			t.Errorf("%s: %q, want %q", k, got[k], v)
		}
	}
	if len(got) != len(want) {
		t.Errorf("accesos de más: %v", got)
	}
}
