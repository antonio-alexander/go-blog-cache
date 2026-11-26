package data

const (
	RouteCache           string = "/cache"
	RouteSleep           string = "/sleep"
	RouteEmployees       string = "/employees"
	RouteEmployeesSearch string = RouteEmployees + "/search"
	RouteEmployeesEmpNo  string = RouteEmployees + "/{" + PathEmpNo + "}"
	RouteEmployeesEmpNof string = RouteEmployees + "/%d"
)

const PathEmpNo string = "emp_no"

const ParameterEmpNos string = "emp_nos"

type Request struct {
	EmployeePartial EmployeePartial `json:"employee_partial"`
}

type Response struct {
	Employee  *Employee   `json:"employee,omitempty"`
	Employees []*Employee `json:"employees,omitempty"`
}
