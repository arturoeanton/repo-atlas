package datamodel

import "testing"

func TestEFModelSnapshot(t *testing.T) {
	dm := build(t, map[string]map[string]string{"pay": {
		"Data/PayContext.cs": `public class PayContext : DbContext {
    public DbSet<Payment> Payments { get; set; }
    public DbSet<Customer> Customers { get; set; }
}`,
		// Class conventions would name the FK column CustomerId on table Payments too,
		// but the snapshot is the source of truth (column names, types, keys).
		"Models/Payment.cs": `public class Payment {
    public int Id { get; set; }
    public decimal Amount { get; set; }
    public Customer Customer { get; set; }
}`,
		"Migrations/PayContextModelSnapshot.cs": `[DbContext(typeof(PayContext))]
partial class PayContextModelSnapshot : ModelSnapshot
{
    protected override void BuildModel(ModelBuilder modelBuilder)
    {
        modelBuilder
            .HasAnnotation("ProductVersion", "8.0.0");
        NpgsqlModelBuilderExtensions.UseIdentityByDefaultColumns(modelBuilder);

        modelBuilder.Entity("Pay.Models.Customer", b =>
            {
                b.Property<int>("Id")
                    .ValueGeneratedOnAdd()
                    .HasColumnType("integer");

                b.Property<string>("Email")
                    .IsRequired()
                    .HasMaxLength(200)
                    .HasColumnType("character varying(200)")
                    .HasColumnName("email_address");

                b.HasKey("Id");

                b.HasIndex("Email")
                    .IsUnique();

                b.ToTable("customers");
            });

        modelBuilder.Entity("Pay.Models.Payment", b =>
            {
                b.Property<int>("Id")
                    .HasColumnType("integer");

                b.Property<decimal>("Amount")
                    .HasColumnType("numeric(12,2)");

                b.Property<int?>("CustomerId")
                    .HasColumnType("integer");

                b.Property<string>("Note")
                    .HasColumnType("text");

                b.HasKey("Id");

                b.HasIndex("CustomerId");

                b.ToTable("Payments", (string)null);
            });

        modelBuilder.Entity("Pay.Models.Payment", b =>
            {
                b.HasOne("Pay.Models.Customer", "Customer")
                    .WithMany("Payments")
                    .HasForeignKey("CustomerId");

                b.Navigation("Customer");
            });
#pragma warning restore 612, 618
    }
}`,
	}})
	want(t, cols(t, dm, "postgres:customers"), "Id PK !, email_address ! U #pii")
	want(t, cols(t, dm, "postgres:payments"), "Id PK !, Amount !, CustomerId ->postgres:customers.Id, Note")
	wantIn(t, rels(dm), "postgres:payments.CustomerId->postgres:customers.Id fk N:1 alta")
	for _, tb := range dm.Tables {
		if tb.ID == "postgres:payments" && (tb.Entity != "Payment" || tb.Sources[0] != "ef") {
			t.Errorf("payments: entity %q sources %v", tb.Entity, tb.Sources)
		}
	}
	if len(dm.Tables) != 2 {
		t.Errorf("tables %d, want 2 (snapshot wins over the class convention)", len(dm.Tables))
	}
}

func TestEFDesignerUsesNewestMigration(t *testing.T) {
	designer := func(table string) string {
		return `partial class M { protected override void BuildTargetModel(ModelBuilder modelBuilder) {
    modelBuilder.Entity("App.Order", b => { b.Property<long>("Id"); b.HasKey("Id"); b.ToTable("` + table + `"); });
} }`
	}
	dm := build(t, map[string]map[string]string{"shop": {
		"Migrations/20240101_Init.Designer.cs":   designer("order_old"),
		"Migrations/20240501_Rename.Designer.cs": designer("orders"),
	}})
	if len(dm.Tables) != 1 || dm.Tables[0].Name != "orders" {
		t.Fatalf("tables %+v", dm.Tables)
	}
}

func TestHibernateHBM(t *testing.T) {
	dm := build(t, map[string]map[string]string{"legacy": {
		"src/main/resources/Event.hbm.xml": `<?xml version="1.0"?>
<!DOCTYPE hibernate-mapping PUBLIC "-//Hibernate/Hibernate Mapping DTD 3.0//EN" "http://www.hibernate.org/dtd/hibernate-mapping-3.0.dtd">
<hibernate-mapping package="org.acme">
  <class name="Person" table="PERSON">
    <id name="id" column="PERSON_ID" type="long"><generator class="native"/></id>
    <property name="email" type="string">
      <column name="EMAIL" not-null="true" unique="true" length="120"/>
    </property>
    <set name="events" table="PERSON_EVENT">
      <key column="PERSON_ID"/>
      <many-to-many column="EVENT_ID" class="org.acme.Event"/>
    </set>
  </class>
  <class name="org.acme.Event" table="EVENTS">
    <id name="id" column="EVENT_ID"/>
    <property name="date" type="timestamp" column="EVENT_DATE" not-null="true"/>
    <many-to-one name="organizer" class="Person" column="ORGANIZER_ID"/>
  </class>
</hibernate-mapping>`,
	}})
	want(t, cols(t, dm, "postgres:person"), "PERSON_ID PK !, EMAIL ! U #pii")
	want(t, cols(t, dm, "postgres:events"), "EVENT_ID PK !, EVENT_DATE !, ORGANIZER_ID ->postgres:person.PERSON_ID")
	want(t, cols(t, dm, "postgres:person_event"), "PERSON_ID PK ! ->postgres:person.PERSON_ID, EVENT_ID PK ! ->postgres:events.EVENT_ID")
	wantIn(t, rels(dm), "postgres:events.ORGANIZER_ID->postgres:person.PERSON_ID orm N:1 alta")
	for _, tb := range dm.Tables {
		if tb.ID == "postgres:events" {
			if tb.Entity != "Event" || tb.Sources[0] != "jpa" || tb.Evidence[0].Line != 14 {
				t.Errorf("events: %+v", tb)
			}
		}
	}
}

func TestLiquibaseChangelogs(t *testing.T) {
	dm := build(t, map[string]map[string]string{"svc": {
		"src/main/resources/db/changelog/001.xml": `<databaseChangeLog xmlns="http://www.liquibase.org/xml/ns/dbchangelog">
  <changeSet id="1" author="a">
    <createTable tableName="customer">
      <column name="id" type="bigint" autoIncrement="true">
        <constraints primaryKey="true" nullable="false"/>
      </column>
      <column name="name" type="varchar(100)"/>
    </createTable>
  </changeSet>
</databaseChangeLog>`,
		"src/main/resources/db/changelog/002.yaml": `databaseChangeLog:
  - changeSet:
      id: 2
      author: a
      changes:
        - createTable:
            tableName: purchase
            columns:
              - column:
                  name: id
                  type: bigint
                  constraints:
                    primaryKey: true
              - column:
                  name: customer_id
                  type: bigint
                  constraints:
                    nullable: false
        - addForeignKeyConstraint:
            baseTableName: purchase
            baseColumnNames: customer_id
            referencedTableName: customer
            referencedColumnNames: id
            constraintName: fk_purchase_customer
`,
	}})
	want(t, cols(t, dm, "postgres:customer"), "id PK !, name")
	want(t, cols(t, dm, "postgres:purchase"), "id PK !, customer_id ! ->postgres:customer.id")
	wantIn(t, rels(dm), "postgres:purchase.customer_id->postgres:customer.id fk N:1 alta")
}
