package classes

import (
	"context"
	"testing"
)

func TestKotlin(t *testing.T) {
	m := Build(context.Background(), map[string]map[string][]byte{"k": {"src/Order.kt": []byte(`package k

open class Base

interface Payable {
    fun pay(a: Int): Long
}

class Customer

class Order(val id: Long, private val customer: Customer) : Base(), Payable {
    private val items: List<Customer> = emptyList()

    override fun pay(a: Int): Long {
        return 1L
    }
}

enum class Status { A, B }
`)}})
	o := find(t, m, "k", "Order")
	if hasRel(m, o, find(t, m, "k", "Base"), RelExtends) == nil || hasRel(m, o, find(t, m, "k", "Payable"), RelImplements) == nil {
		t.Errorf("kotlin heritage; fields %s methods %s ext %v", names(o.Fields), names(o.Methods), o.External)
	}
	if hasRel(m, o, find(t, m, "k", "Customer"), RelAssociation) == nil {
		t.Errorf("kotlin fields %s", names(o.Fields))
	}
	if s := find(t, m, "k", "Status"); s.Kind != KindEnum {
		t.Errorf("kotlin enum %+v", s)
	}
}
